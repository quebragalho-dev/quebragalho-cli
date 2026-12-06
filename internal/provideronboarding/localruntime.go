package provideronboarding

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/quebragalho-dev/quebragalho-cli/internal/providercatalog"
	"github.com/quebragalho-dev/quebragalho-cli/internal/providermodelcatalog"
)

type LocalRuntime struct {
	CatalogID    string
	Name         string
	BaseURL      string
	DefaultModel string
	RequiresKey  bool
}

type DetectedLocalRuntime struct {
	LocalRuntime
	Reachable bool
	Models    []string
}

type LocalDetectOptions struct {
	HTTPClient *http.Client
	Timeout    time.Duration
	Candidates []LocalRuntime
}

const defaultLocalProbeTimeout = 400 * time.Millisecond

func LocalRuntimeCandidates() []LocalRuntime {
	candidates := make([]LocalRuntime, 0, 2)
	for _, descriptor := range providercatalog.All() {
		if !descriptor.Local {
			continue
		}
		candidates = append(candidates, LocalRuntime{
			CatalogID:    descriptor.ID,
			Name:         descriptor.Name,
			BaseURL:      descriptor.DefaultBaseURL,
			DefaultModel: descriptor.DefaultModel,
			RequiresKey:  descriptor.RequiresAuth,
		})
	}
	return candidates
}

func DetectLocalRuntimes(ctx context.Context, options LocalDetectOptions) []DetectedLocalRuntime {
	candidates := options.Candidates
	if len(candidates) == 0 {
		candidates = LocalRuntimeCandidates()
	}
	timeout := options.Timeout
	if timeout <= 0 {
		timeout = defaultLocalProbeTimeout
	}
	client := options.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: timeout}
	}

	detected := make([]DetectedLocalRuntime, 0, len(candidates))
	for _, candidate := range candidates {
		models, reachable := probeLocalRuntime(ctx, client, timeout, candidate)
		if !reachable {
			continue
		}
		detected = append(detected, DetectedLocalRuntime{
			LocalRuntime: candidate,
			Reachable:    true,
			Models:       models,
		})
	}
	return detected
}

func (runtime DetectedLocalRuntime) SetupAction() Action {
	descriptor := providercatalog.Descriptor{ID: runtime.CatalogID, RequiresAuth: false}
	model := runtime.AdoptModel()
	name := strings.TrimSpace(runtime.Name)
	if name == "" {
		name = runtime.CatalogID
	}
	if model == "" && len(runtime.Models) > 0 {
		return Action{
			Label:  "Load a chat model",
			Detail: "Detected " + name + " on " + runtime.BaseURL + " but no usable chat model ID was discovered. Load a chat model in " + name + ", then run qg providers detect again.",
		}
	}
	command := SetupCommandWithModel(descriptor, runtime.Name, model, true)
	if command == "" {
		return Action{
			Label:  "Use interactive setup",
			Detail: "A setup value cannot be safely included in a command for all supported shells. Run qg setup and select or enter the model there.",
		}
	}
	detail := "Detected " + name + " on " + runtime.BaseURL + " — no API key required."
	if model != "" {
		detail = "Detected " + name + " on " + runtime.BaseURL + " serving " + model + " — no API key required."
	}
	return Action{
		Label:   "Use local runtime",
		Command: command,
		Detail:  detail,
	}
}

func (runtime DetectedLocalRuntime) AdoptModel() string {
	want := strings.TrimSpace(runtime.DefaultModel)
	first := ""
	defaultAlias := ""
	for _, raw := range runtime.Models {
		id := strings.TrimSpace(raw)
		if id == "" || providermodelcatalog.IsKnownNonCodingModelID(id) {
			continue
		}
		if id == want {
			return id
		}
		if runtime.CatalogID == "ollama" && want != "" && !strings.Contains(want, ":") && id == want+":latest" {
			defaultAlias = id
		}
		if first == "" {
			first = id
		}
	}
	if defaultAlias != "" {
		return defaultAlias
	}
	return first
}

func probeLocalRuntime(ctx context.Context, client *http.Client, timeout time.Duration, candidate LocalRuntime) ([]string, bool) {
	endpoint := localModelsEndpoint(candidate.BaseURL)
	if endpoint == "" {
		return nil, false
	}
	probeCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	request, err := http.NewRequestWithContext(probeCtx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, false
	}
	response, err := client.Do(request)
	if err != nil {
		return nil, false
	}
	defer func() {
		_ = response.Body.Close()
	}()
	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		return nil, false
	}
	return decodeLocalModelIDs(response.Body), true
}

func decodeLocalModelIDs(body io.Reader) []string {
	data, err := io.ReadAll(io.LimitReader(body, 256*1024))
	if err != nil {
		return nil
	}
	var parsed struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(data, &parsed); err != nil {
		return nil
	}
	ids := make([]string, 0, len(parsed.Data))
	seen := map[string]bool{}
	for _, entry := range parsed.Data {
		id := strings.TrimSpace(entry.ID)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		ids = append(ids, id)
	}
	if len(ids) == 0 {
		return nil
	}
	return ids
}

func localModelsEndpoint(baseURL string) string {
	trimmed := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if trimmed == "" {
		return ""
	}
	return trimmed + "/models"
}
