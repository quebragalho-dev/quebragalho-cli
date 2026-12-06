package tools

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"io"
	"math/big"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/quebragalho-dev/quebragalho-cli/internal/imageinput"
	"github.com/quebragalho-dev/quebragalho-cli/internal/mediagen"
	"github.com/quebragalho-dev/quebragalho-cli/internal/qgaccount"
)

const videoTrackCancelTimeout = 10 * time.Second

type VideoJobTracker interface {
	TrackVideo(jobID, model, display, prompt string, seconds int, resolution, costBRL string) error
}

type GenerateVideoTool struct {
	account       *qgaccount.Client
	media         *mediagen.Client
	workspaceRoot string
	tracker       VideoJobTracker
	quotes        mediaQuotes
}

func NewGenerateVideoTool(account *qgaccount.Client, workspaceRoot string, tracker VideoJobTracker) *GenerateVideoTool {
	var media *mediagen.Client
	if account != nil {
		media = mediagen.NewClient(account)
	}
	return &GenerateVideoTool{account: account, media: media, workspaceRoot: strings.TrimSpace(workspaceRoot), tracker: tracker}
}

func (t *GenerateVideoTool) Name() string { return GenerateVideoToolName }

func (t *GenerateVideoTool) Description() string {
	return "Generate a video with a QG video model and track it to completion. Call ONLY when the human explicitly named a video model in this turn's message; " +
		"pass that exact model id or display name as `model`. " +
		"`seconds` is required: if the human did not give a duration, use the smallest the model accepts (for example 6 for minimax-h3, 5 for seedance-2.5). " +
		"When the human asks to animate or start from an image (for example, an image generated under qg-media/), pass its workspace-relative path as `first_frame`. " +
		"If the human did not name a model, do NOT call this tool."
}

func (t *GenerateVideoTool) Parameters() Schema {
	return Schema{
		Type: "object",
		Properties: map[string]PropertySchema{
			"model":  {Type: "string", Description: "Video model id or display name, exactly as the human named it."},
			"prompt": {Type: "string", Description: "Scene and motion to generate, in any language."},
			"seconds": {
				Type:        "integer",
				Description: "Duration in whole seconds. Required: when the human gives none, use the smallest the model accepts (for example 6 for minimax-h3, 5 for seedance-2.5).",
			},
			"resolution": {
				Type:        "string",
				Description: "Generation resolution. Defaults to the cheapest resolution with a published price for the model; only resolutions with a published price are accepted.",
			},
			"aspect_ratio": {
				Type:        "string",
				Description: "Optional aspect ratio: 16:9, 9:16, or 1:1. Omitted when empty.",
				Enum:        []string{"16:9", "9:16", "1:1"},
			},
			"first_frame": {
				Type:        "string",
				Description: "Optional still image inside the workspace to use as the video's first frame. Set it when the human asks to animate or start from an image (for example, an image generated under qg-media/). Path relative to the workspace; PNG, JPEG, or WebP up to 10 MiB; symlinks are refused.",
			},
		},
		Required: []string{"model", "prompt", "seconds"},
	}
}

func (t *GenerateVideoTool) Safety() Safety {
	return Safety{
		SideEffect: SideEffectWrite,
		Permission: PermissionPrompt,
		Reason:     "Gera um vídeo com modelo de mídia e gasta saldo pago. Sempre pede aprovação com modelo, duração, resolução, preço e saldo.",
	}
}

func (t *GenerateVideoTool) ExplicitModelArg() string { return "model" }

func (t *GenerateVideoTool) MediaKind() string { return MediaKindVideo }

func (t *GenerateVideoTool) SpendingApprovalReason(ctx context.Context, args map[string]any) (string, error) {
	if t.tracker == nil {
		return "", fmt.Errorf("geração de vídeo só funciona no terminal do qg (precisa acompanhar o progresso). Use o qg no terminal ou /video")
	}
	framePath, _, frameHash, err := t.resolveFirstFrame(args)
	if err != nil {
		return "", err
	}
	entry, _, resolution, seconds, err := t.resolveVideoInput(ctx, args)
	if err != nil {
		return "", err
	}
	balance, err := t.account.Balance(ctx)
	if err != nil {
		return "", fmt.Errorf("não foi possível consultar o saldo: %v", err)
	}
	estimate, err := mediagen.EstimateVideo(entry, resolution, seconds, balance)
	if err != nil {
		return "", err
	}
	t.quotes.store(videoQuoteKey(entry.ID, seconds, resolution, videoQuoteAspect(args), framePath, frameHash), estimate.PriceBRL)
	approval, err := estimate.ApprovalText()
	if err != nil {
		return "", err
	}
	if framePath != "" {
		approval += "\nquadro inicial: " + framePath
	}
	return approval, nil
}

func (t *GenerateVideoTool) resolveVideoInput(ctx context.Context, args map[string]any) (qgaccount.ModelInfo, string, string, int, error) {
	if t.account == nil {
		return qgaccount.ModelInfo{}, "", "", 0, fmt.Errorf("geração de vídeo indisponível: sem conta do QG")
	}
	modelID, _ := args["model"].(string)
	modelID = strings.TrimSpace(modelID)
	if modelID == "" {
		return qgaccount.ModelInfo{}, "", "", 0, fmt.Errorf("geração de vídeo: informe o modelo (ex.: minimax-h3)")
	}
	prompt, _ := args["prompt"].(string)
	if strings.TrimSpace(prompt) == "" {
		return qgaccount.ModelInfo{}, "", "", 0, fmt.Errorf("geração de vídeo: descreva a cena")
	}
	aspectRatio, _ := args["aspect_ratio"].(string)
	aspectRatio = strings.TrimSpace(aspectRatio)
	if aspectRatio != "" && aspectRatio != "16:9" && aspectRatio != "9:16" && aspectRatio != "1:1" {
		return qgaccount.ModelInfo{}, "", "", 0, fmt.Errorf("geração de vídeo: proporção inválida %q (use 16:9, 9:16 ou 1:1)", aspectRatio)
	}
	seconds, ok := parseVideoSeconds(args["seconds"])
	if !ok {
		return qgaccount.ModelInfo{}, "", "", 0, fmt.Errorf("geração de vídeo: duração inválida, informe os segundos (ex.: 6)")
	}
	models, err := t.account.Models(ctx)
	if err != nil {
		return qgaccount.ModelInfo{}, "", "", 0, fmt.Errorf("não foi possível consultar os modelos de vídeo: %v", err)
	}
	entry, found := matchVideoModel(models, modelID)
	if !found {
		return qgaccount.ModelInfo{}, "", "", 0, fmt.Errorf("o modelo %s não é um modelo de vídeo publicado (%s). Sem modelo publicado, o qg não gera", modelID, videoModelOptions(models))
	}
	resolution, _ := args["resolution"].(string)
	resolution = strings.TrimSpace(resolution)
	if resolution == "" {
		resolution = cheapestVideoResolution(entry)
		if resolution == "" {
			return qgaccount.ModelInfo{}, "", "", 0, fmt.Errorf("o modelo %s não tem preço publicado para vídeo. Sem preço, o qg não gera", modelLabel(entry))
		}
	}
	return entry, entry.ID, resolution, seconds, nil
}

func (t *GenerateVideoTool) Run(ctx context.Context, args map[string]any) Result {
	fail := func(err error) Result {
		return Result{Status: StatusError, Output: "Error: " + err.Error()}
	}
	failGateway := func(err error) Result {
		return Result{Status: StatusError, Output: "Error: " + joinNoRetry(err.Error())}
	}
	if t.tracker == nil {
		return fail(fmt.Errorf("geração de vídeo só funciona no terminal do qg (precisa acompanhar o progresso). Use o qg no terminal ou /video"))
	}
	if t.account == nil || t.media == nil {
		return fail(fmt.Errorf("geração de vídeo indisponível: sem conta do QG"))
	}
	if strings.TrimSpace(t.workspaceRoot) == "" {
		return fail(fmt.Errorf("geração de vídeo: pasta de trabalho indisponível"))
	}
	framePath, frameURI, frameHash, err := t.resolveFirstFrame(args)
	if err != nil {
		return fail(err)
	}
	entry, modelID, resolution, seconds, err := t.resolveVideoInput(ctx, args)
	if err != nil {
		return fail(err)
	}
	prompt, _ := args["prompt"].(string)
	aspectRatio, _ := args["aspect_ratio"].(string)
	balance, err := t.account.Balance(ctx)
	if err != nil {
		return fail(fmt.Errorf("não foi possível consultar o saldo: %v", err))
	}
	estimate, err := mediagen.EstimateVideo(entry, resolution, seconds, balance)
	if err != nil {
		return fail(err)
	}
	approved, ok := t.quotes.consume(videoQuoteKey(modelID, seconds, resolution, videoQuoteAspect(args), framePath, frameHash))
	if !ok || quotePriceHigher(estimate.PriceBRL, approved) {
		return fail(fmt.Errorf("o preço mudou desde a aprovação; peça de novo"))
	}
	job, err := t.media.CreateVideo(ctx, mediagen.VideoRequest{
		Model:          modelID,
		Prompt:         strings.TrimSpace(prompt),
		Seconds:        seconds,
		Resolution:     resolution,
		AspectRatio:    strings.TrimSpace(aspectRatio),
		InputReference: frameURI,
	})
	if err != nil {
		return failGateway(err)
	}
	displayName := modelID
	if entry.DisplayName != nil && strings.TrimSpace(*entry.DisplayName) != "" {
		displayName = strings.TrimSpace(*entry.DisplayName)
	}
	if err := t.tracker.TrackVideo(job.ID, modelID, displayName, strings.TrimSpace(prompt), seconds, resolution, estimate.PriceBRL); err != nil {
		cancelCtx, cancel := context.WithTimeout(context.Background(), videoTrackCancelTimeout)
		cancelErr := t.media.CancelVideo(cancelCtx, job.ID)
		cancel()
		if cancelErr != nil {
			return failGateway(fmt.Errorf("o vídeo foi criado (job %s), mas não entrou no acompanhamento (%v) e a reserva pode não ter sido devolvida (%v). O vídeo pode ser cobrado — confira o job %s no gateway antes de gerar de novo", job.ID, err, cancelErr, job.ID))
		}
		return failGateway(fmt.Errorf("o vídeo foi criado (job %s), mas não entrou no acompanhamento (%v); a reserva foi devolvida (job cancelado, sem cobrança). Peça de novo se ainda quiser o vídeo", job.ID, err))
	}
	return Result{
		Status: StatusOK,
		Output: fmt.Sprintf("Video generation started: job %s (model %s, %ds, %s, %s). I will tell you when it is done and save it under qg-media/. Do not call generate_video again for this request.",
			job.ID, modelID, seconds, resolution, estimate.PriceBRL),
		Meta: map[string]string{
			MediaModelMetaKey:   displayName,
			MediaCostBRLMetaKey: estimate.PriceBRL,
		},
	}
}

func matchVideoModel(models []qgaccount.ModelInfo, idOrName string) (qgaccount.ModelInfo, bool) {
	for _, entry := range qgaccount.VideoModels(models) {
		if entry.ID == idOrName {
			return entry, true
		}
	}
	for _, entry := range qgaccount.VideoModels(models) {
		if entry.DisplayName != nil && strings.EqualFold(strings.TrimSpace(*entry.DisplayName), idOrName) {
			return entry, true
		}
	}
	return qgaccount.ModelInfo{}, false
}

func videoModelOptions(models []qgaccount.ModelInfo) string {
	names := make([]string, 0, len(models))
	for _, entry := range qgaccount.VideoModels(models) {
		if entry.DisplayName != nil && strings.TrimSpace(*entry.DisplayName) != "" {
			names = append(names, strings.TrimSpace(*entry.DisplayName))
		} else if strings.TrimSpace(entry.ID) != "" {
			names = append(names, strings.TrimSpace(entry.ID))
		}
	}
	return strings.Join(names, ", ")
}

func modelLabel(entry qgaccount.ModelInfo) string {
	if entry.DisplayName != nil && strings.TrimSpace(*entry.DisplayName) != "" {
		return strings.TrimSpace(*entry.DisplayName)
	}
	return entry.ID
}

func cheapestVideoResolution(entry qgaccount.ModelInfo) string {
	best := ""
	var bestPrice *big.Rat
	for _, row := range entry.VideoPricingBRL {
		resolution := strings.TrimSpace(row.Resolution)
		if resolution == "" {
			continue
		}
		price, ok := new(big.Rat).SetString(strings.TrimSpace(row.PricePerSecond))
		if !ok || price.Sign() <= 0 {
			continue
		}
		if bestPrice == nil || price.Cmp(bestPrice) < 0 {
			bestPrice = price
			best = resolution
		}
	}
	return best
}

func videoQuoteAspect(args map[string]any) string {
	aspect, _ := args["aspect_ratio"].(string)
	return strings.TrimSpace(aspect)
}

func videoQuoteKey(modelID string, seconds int, resolution, aspect, framePath, frameHash string) string {
	return mediaQuoteKey(modelID, strconv.Itoa(seconds), resolution, aspect, framePath, frameHash)
}

func (t *GenerateVideoTool) resolveFirstFrame(args map[string]any) (relPath, dataURI, hashHex string, err error) {
	raw, _ := args["first_frame"].(string)
	if strings.TrimSpace(raw) == "" {
		return "", "", "", nil
	}
	if strings.TrimSpace(t.workspaceRoot) == "" {
		return "", "", "", fmt.Errorf("geração de vídeo: pasta de trabalho indisponível")
	}
	rel, err := videoFrameRelPath(t.workspaceRoot, raw)
	if err != nil {
		return "", "", "", err
	}
	data, err := videoFrameRead(t.workspaceRoot, rel)
	if err != nil {
		return "", "", "", err
	}
	subtype, ok := videoFrameImageType(data)
	if !ok {
		return "", "", "", fmt.Errorf("quadro inicial %s: tipo de imagem não suportado (use png, jpeg ou webp)", rel)
	}
	sum := sha256.Sum256(data)
	return filepath.ToSlash(rel), "data:image/" + subtype + ";base64," + base64.StdEncoding.EncodeToString(data), fmt.Sprintf("%x", sum), nil
}

func videoFrameRelPath(workspaceRoot, arg string) (string, error) {
	p := strings.TrimSpace(arg)
	if filepath.IsAbs(p) {
		rel, err := filepath.Rel(workspaceRoot, filepath.Clean(p))
		if err != nil {
			return "", fmt.Errorf("quadro inicial fora da pasta de trabalho: %s. Informe o caminho relativo à pasta de trabalho", strings.TrimSpace(arg))
		}
		p = rel
	}
	p = filepath.Clean(p)
	if p == "." || p == ".." || p == string(filepath.Separator) || strings.HasPrefix(p, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("quadro inicial fora da pasta de trabalho: %s. Informe o caminho relativo à pasta de trabalho", strings.TrimSpace(arg))
	}
	return p, nil
}

func videoFrameRead(workspaceRoot, rel string) ([]byte, error) {
	root, err := os.OpenRoot(workspaceRoot)
	if err != nil {
		return nil, fmt.Errorf("quadro inicial: não foi possível abrir a pasta de trabalho: %v", err)
	}
	defer func() { _ = root.Close() }()
	if info, err := root.Lstat(rel); err != nil {
		return nil, fmt.Errorf("quadro inicial %s indisponível: %v. Informe um caminho de imagem dentro da pasta de trabalho", rel, err)
	} else if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("quadro inicial %s não é um arquivo regular (sem links, pastas ou dispositivos)", rel)
	}
	file, err := root.Open(rel)
	if err != nil {
		return nil, fmt.Errorf("quadro inicial %s indisponível: %v. Informe um caminho de imagem dentro da pasta de trabalho", rel, err)
	}
	defer func() { _ = file.Close() }()
	if info, err := file.Stat(); err != nil || !info.Mode().IsRegular() {
		return nil, fmt.Errorf("quadro inicial %s não é um arquivo regular (sem links, pastas ou dispositivos)", rel)
	}
	data, err := io.ReadAll(io.LimitReader(file, imageinput.MaxImageBytes+1))
	if err != nil {
		return nil, fmt.Errorf("quadro inicial %s não pôde ser lido: %v", rel, err)
	}
	if int64(len(data)) > imageinput.MaxImageBytes {
		return nil, fmt.Errorf("quadro inicial %s maior que o limite de 10 MiB", rel)
	}
	return data, nil
}

func videoFrameImageType(data []byte) (string, bool) {
	if len(data) >= 8 && data[0] == 0x89 && data[1] == 'P' && data[2] == 'N' && data[3] == 'G' &&
		data[4] == 0x0D && data[5] == 0x0A && data[6] == 0x1A && data[7] == 0x0A {
		return "png", true
	}
	if len(data) >= 3 && data[0] == 0xFF && data[1] == 0xD8 && data[2] == 0xFF {
		return "jpeg", true
	}
	if len(data) >= 12 && string(data[0:4]) == "RIFF" && string(data[8:12]) == "WEBP" {
		return "webp", true
	}
	return "", false
}

func parseVideoSeconds(value any) (int, bool) {
	switch seconds := value.(type) {
	case int:
		if seconds > 0 {
			return seconds, true
		}
	case float64:
		if seconds > 0 && seconds == float64(int(seconds)) {
			return int(seconds), true
		}
	case string:
		if n, err := strconv.Atoi(strings.TrimSpace(seconds)); err == nil && n > 0 {
			return n, true
		}
	}
	return 0, false
}
