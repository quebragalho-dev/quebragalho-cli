package dictation

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

type LocalConfig struct {
	Binary     string
	ModelPath  string
	NumThreads int
	Online     bool

	runOutput commandOutputRunner
	tempDir   func() (string, error)
}

type localTranscriber struct {
	cfg LocalConfig
}

func NewLocalTranscriber(cfg LocalConfig) (Transcriber, error) {
	if strings.TrimSpace(cfg.ModelPath) == "" {
		return nil, &SetupError{
			Tool: "modelo de ditado local",
			Hint: "defina stt.localModelPath para uma pasta de modelo sherpa-onnx (rode /stt-model para escolher e baixar um)",
		}
	}
	if cfg.Binary == "" {
		if cfg.Online {
			cfg.Binary = "sherpa-onnx"
		} else {
			cfg.Binary = "sherpa-onnx-offline"
		}
	}
	if cfg.runOutput == nil {
		cfg.runOutput = runCommandOutput
	}
	if cfg.tempDir == nil {
		cfg.tempDir = audioSpillDir
	}
	return &localTranscriber{cfg: cfg}, nil
}

func (l *localTranscriber) Transcribe(ctx context.Context, audio []byte) (string, error) {
	if len(audio) == 0 {
		return "", errors.New("no audio to transcribe")
	}
	modelArgs, err := detectModelArgsFor(l.cfg.ModelPath, l.cfg.Online)
	if err != nil {
		return "", err
	}

	dir, err := l.cfg.tempDir()
	if err != nil {
		return "", fmt.Errorf("preparing dictation temp dir: %w", err)
	}
	ext := ".wav"
	if SniffFormat(audio) == FormatM4A {
		ext = ".m4a"
	}
	tmp, err := os.CreateTemp(dir, "stt-*"+ext)
	if err != nil {
		return "", fmt.Errorf("staging audio for transcription: %w", err)
	}
	path := tmp.Name()
	defer os.Remove(path)
	if _, err := tmp.Write(audio); err != nil {
		tmp.Close()
		return "", err
	}
	if err := tmp.Close(); err != nil {
		return "", err
	}

	args := make([]string, 0, len(modelArgs)+3)
	args = append(args, modelArgs...)
	args = append(args, "--num-threads="+strconv.Itoa(effectiveNumThreads(l.cfg.NumThreads)))
	args = append(args, path)

	if err := ctx.Err(); err != nil {
		return "", err
	}
	out, err := l.cfg.runOutput(ctx, l.cfg.Binary, args...)
	if err != nil {
		if errors.Is(err, exec.ErrNotFound) || errors.Is(err, os.ErrNotExist) {
			hint := "instale o sherpa-onnx e coloque o binário sherpa-onnx-offline no PATH (ou rode /stt-model para baixar o motor)"
			if l.cfg.Online {
				hint = "instale o sherpa-onnx e coloque o binário sherpa-onnx no PATH (ou rode /stt-model para baixar o motor)"
			}
			return "", &SetupError{
				Tool: l.cfg.Binary,
				Hint: hint,
			}
		}
		return "", fmt.Errorf("sherpa-onnx transcription failed: %w (%s)", err, lastLines(out, 3))
	}
	text := parseSherpaOutput(out)
	if text == "" {
		return "", fmt.Errorf("sherpa-onnx produced no transcript (output: %s)", lastLines(out, 3))
	}
	return text, nil
}

var localNumCPU = runtime.NumCPU

func effectiveNumThreads(cfgNum int) int {
	if cfgNum > 0 {
		return cfgNum
	}
	n := localNumCPU()
	if n < 1 {
		n = 1
	}
	if n > 4 {
		n = 4
	}
	return n
}

func detectModelArgs(dir string) ([]string, error) {
	return detectModelArgsFor(dir, false)
}

func scanModelDir(dir string) (dirName string, files map[string]string, tokens string, err error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", nil, "", &SetupError{
			Tool: "modelo de ditado local",
			Hint: fmt.Sprintf("stt.localModelPath %q não pode ser lido: %v", dir, err),
		}
	}
	files = map[string]string{}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		files[strings.ToLower(e.Name())] = filepath.Join(dir, e.Name())
	}

	tokens = findTokensFile(files)
	if tokens == "" {
		return "", nil, "", &SetupError{
			Tool: "modelo de ditado local",
			Hint: fmt.Sprintf("nenhum tokens.txt em stt.localModelPath %q — é uma pasta de modelo sherpa-onnx?", dir),
		}
	}
	return strings.ToLower(filepath.Base(dir)), files, tokens, nil
}

func detectModelArgsFor(dir string, online bool) ([]string, error) {
	dirName, files, tokens, err := scanModelDir(dir)
	if err != nil {
		return nil, err
	}

	if pre := findContains(files, "preprocess"); pre != "" {
		enc := findContains(files, "encode")
		unc := findOnnxMatching(files, "uncached", "")
		cac := findOnnxMatching(files, "cached", "uncached")
		if enc != "" && unc != "" && cac != "" {
			return []string{
				"--moonshine-preprocessor=" + pre,
				"--moonshine-encoder=" + enc,
				"--moonshine-uncached-decoder=" + unc,
				"--moonshine-cached-decoder=" + cac,
				"--tokens=" + tokens,
			}, nil
		}
	}

	if set := consistentQuantizedSet(files, "encoder", "decoder", "joiner"); set != nil {
		args := []string{"--encoder=" + set[0], "--decoder=" + set[1], "--joiner=" + set[2], "--tokens=" + tokens}
		if online {
			if mt := onlineTransducerModelType(dirName); mt != "" {
				args = append(args, "--model-type="+mt)
			}
		}
		return args, nil
	}

	if online && nameMatchesFamily(dirName, files, []string{"paraformer"}) {
		if set := consistentQuantizedSet(files, "encoder", "decoder"); set != nil {
			return []string{"--paraformer-encoder=" + set[0], "--paraformer-decoder=" + set[1], "--tokens=" + tokens}, nil
		}
	}

	for _, fam := range encoderDecoderFamilies {
		if nameMatchesFamily(dirName, files, fam.match) {
			if set := consistentQuantizedSet(files, "encoder", "decoder"); set != nil {
				return []string{fam.encoderFlag + "=" + set[0], fam.decoderFlag + "=" + set[1], "--tokens=" + tokens}, nil
			}
		}
	}

	if set := consistentQuantizedSet(files, "encoder", "decoder"); set != nil {
		return []string{"--whisper-encoder=" + set[0], "--whisper-decoder=" + set[1], "--tokens=" + tokens}, nil
	}

	if m := singleModelOnnx(files); m != "" {
		families := singleModelFamilies
		if online {
			families = onlineSingleModelFamilies
		}
		for _, fam := range families {
			if nameMatchesFamily(dirName, files, fam.match) {
				return []string{fam.flag + "=" + m, "--tokens=" + tokens}, nil
			}
		}
	}

	return nil, &SetupError{
		Tool: "modelo de ditado local",
		Hint: fmt.Sprintf("não reconheci o modelo em %q (rode /stt-model para baixar um modelo suportado)", dir),
	}
}

var singleModelFamilies = []struct {
	match []string
	flag  string
}{
	{[]string{"fire-red-asr2-ctc", "fire-red-asr-ctc", "fire-red-asr", "firered"}, "--fire-red-asr-ctc"},
	{[]string{"nemo-ctc", "nemo_ctc"}, "--nemo-ctc-model"},
	{[]string{"zipformer2-ctc", "zipformer-ctc"}, "--zipformer-ctc-model"},
	{[]string{"telespeech"}, "--telespeech-ctc"},
	{[]string{"wenet"}, "--wenet-ctc-model"},
	{[]string{"dolphin"}, "--dolphin-model"},
	{[]string{"omnilingual"}, "--omnilingual-asr-model"},
	{[]string{"medasr"}, "--medasr"},
	{[]string{"tdnn"}, "--tdnn-model"},
	{[]string{"sense-voice", "sensevoice"}, "--sense-voice-model"},
	{[]string{"paraformer"}, "--paraformer"},
}

var onlineSingleModelFamilies = []struct {
	match []string
	flag  string
}{
	{[]string{"zipformer2-ctc", "zipformer-ctc"}, "--zipformer2-ctc-model"},
	{[]string{"nemo-ctc", "nemo_ctc"}, "--nemo-ctc-model"},
	{[]string{"wenet"}, "--wenet-ctc-model"},
	{[]string{"t-one-ctc", "t_one_ctc"}, "--t-one-ctc-model"},
}

var encoderDecoderFamilies = []struct {
	match       []string
	encoderFlag string
	decoderFlag string
}{
	{[]string{"fire-red-asr"}, "--fire-red-asr-encoder", "--fire-red-asr-decoder"},
	{[]string{"canary"}, "--canary-encoder", "--canary-decoder"},
	{[]string{"cohere"}, "--cohere-transcribe-encoder", "--cohere-transcribe-decoder"},
}

func onlineTransducerModelType(dirName string) string {
	if strings.Contains(dirName, "streaming-zipformer-en-kroko") {
		return "zipformer2"
	}
	return ""
}

func nameMatchesFamily(dirName string, files map[string]string, subs []string) bool {
	for _, sub := range subs {
		if strings.Contains(dirName, sub) {
			return true
		}
		for name := range files {
			if strings.HasSuffix(name, ".onnx") && strings.Contains(name, sub) {
				return true
			}
		}
	}
	return false
}

func consistentQuantizedSet(files map[string]string, roles ...string) []string {
	pick := func(role string, int8Only bool) string {
		for name, path := range files {
			if !strings.HasSuffix(name, ".onnx") || !strings.Contains(name, role) {
				continue
			}
			if int8Only && !strings.Contains(name, "int8") {
				continue
			}
			return path
		}
		return ""
	}
	out := make([]string, len(roles))
	for i, role := range roles {
		p := pick(role, true)
		if p == "" {
			p = pick(role, false)
		}
		if p == "" {
			return nil
		}
		out[i] = p
	}
	return out
}

func findTokensFile(files map[string]string) string {
	if p := files["tokens.txt"]; p != "" {
		return p
	}
	for name, path := range files {
		if strings.HasSuffix(name, "tokens.txt") {
			return path
		}
	}
	return ""
}

func singleModelOnnx(files map[string]string) string {
	best := ""
	for name, path := range files {
		if !strings.HasSuffix(name, ".onnx") {
			continue
		}
		if strings.Contains(name, "int8") {
			return path
		}
		best = path
	}
	return best
}

func findOnnxMatching(files map[string]string, must, exclude string) string {
	for name, path := range files {
		if !strings.HasSuffix(name, ".onnx") || !strings.Contains(name, must) {
			continue
		}
		if exclude != "" && strings.Contains(name, exclude) {
			continue
		}
		return path
	}
	return ""
}

func findContains(files map[string]string, substr string) string {
	for name, path := range files {
		if strings.HasSuffix(name, ".onnx") && strings.Contains(name, substr) {
			return path
		}
	}
	return ""
}

func parseSherpaOutput(out []byte) string {
	for _, line := range bytes.Split(out, []byte("\n")) {
		trimmed := bytes.TrimSpace(line)
		if len(trimmed) == 0 || trimmed[0] != '{' {
			continue
		}
		var parsed struct {
			Text string `json:"text"`
		}
		if err := json.Unmarshal(trimmed, &parsed); err == nil && strings.TrimSpace(parsed.Text) != "" {
			return strings.TrimSpace(parsed.Text)
		}
	}
	return ""
}

func lastLines(out []byte, n int) string {
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, " | ")
}

func (l *localTranscriber) StreamTranscribe(context.Context, <-chan []byte, func(string, bool)) (string, error) {
	return "", ErrStreamingUnsupported
}
