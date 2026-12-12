package codeassist

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/quebragalho-dev/quebragalho-cli/internal/providercatalog"
	"github.com/quebragalho-dev/quebragalho-cli/internal/providers/gemini"
	"github.com/quebragalho-dev/quebragalho-cli/internal/providers/providerio"
	"github.com/quebragalho-dev/quebragalho-cli/internal/qgruntime"
)

const (
	apiVersion          = "v1internal"
	freeTierID          = "free-tier"
	legacyTierID        = "legacy-tier"
	defaultPollInterval = 5 * time.Second
	maxOnboardPolls     = 24
)

var projectEnvVars = []string{"GOOGLE_CLOUD_PROJECT", "GOOGLE_CLOUD_PROJECT_ID"}

type Options struct {
	BaseURL           string
	Model             string
	MaxTokens         int
	CustomHeaders     map[string]string
	HTTPClient        *http.Client
	UserAgent         string
	OAuthResolver     providerio.TokenResolver
	StreamIdleTimeout time.Duration
}

type Provider struct {
	baseURL           string
	model             string
	maxTokens         int
	customHeaders     map[string]string
	httpClient        *http.Client
	userAgent         string
	resolver          providerio.TokenResolver
	streamIdleTimeout time.Duration
	envProject        string
	pollInterval      time.Duration

	projectMu sync.Mutex
	project   string
}

func New(options Options) (*Provider, error) {
	model := gemini.NormalizeModel(options.Model)
	if model == "" {
		return nil, errors.New("code assist provider requires a model")
	}
	if options.OAuthResolver == nil {
		return nil, errors.New("code assist provider requires a Google account login")
	}
	if options.MaxTokens < 0 {
		return nil, errors.New("code assist provider maxTokens must be a positive integer")
	}
	baseURL, err := providerio.NormalizeBaseURL(options.BaseURL, providercatalog.GoogleCodeAssistBaseURL, "Code Assist")
	if err != nil {
		return nil, err
	}
	return &Provider{
		baseURL:           baseURL,
		model:             model,
		maxTokens:         options.MaxTokens,
		customHeaders:     providerio.CopyHeaders(options.CustomHeaders),
		httpClient:        providerio.HTTPClient(options.HTTPClient),
		userAgent:         strings.TrimSpace(options.UserAgent),
		resolver:          options.OAuthResolver,
		streamIdleTimeout: providerio.ResolveStreamIdleTimeout(options.StreamIdleTimeout),
		envProject:        envProject(),
		pollInterval:      defaultPollInterval,
	}, nil
}

func envProject() string {
	for _, name := range projectEnvVars {
		if value := strings.TrimSpace(os.Getenv(name)); value != "" {
			return value
		}
	}
	return ""
}

type generateRequest struct {
	Model        string          `json:"model"`
	Project      string          `json:"project,omitempty"`
	UserPromptID string          `json:"user_prompt_id"`
	Request      json.RawMessage `json:"request"`
}

func (provider *Provider) StreamCompletion(
	ctx context.Context,
	request qgruntime.CompletionRequest,
) (<-chan qgruntime.StreamEvent, error) {
	mapped, err := gemini.NewRequest(request, provider.maxTokens)
	if err != nil {
		return nil, err
	}
	inner, err := json.Marshal(mapped)
	if err != nil {
		return nil, fmt.Errorf("encode Code Assist request: %w", err)
	}

	events := make(chan qgruntime.StreamEvent, 16)
	go func() {
		defer close(events)
		stream := provider.streamer()
		project, err := provider.ensureProject(ctx)
		if err != nil {
			provider.emitSetupError(ctx, stream, err, events)
			return
		}
		body, err := json.Marshal(generateRequest{
			Model:        provider.model,
			Project:      project,
			UserPromptID: newPromptID(),
			Request:      inner,
		})
		if err != nil {
			stream.EmitSendError(ctx, err, events)
			return
		}
		stream.Run(ctx, body, events)
	}()
	return events, nil
}

func (provider *Provider) streamer() gemini.Stream {
	return gemini.Stream{
		HTTPClient:  provider.httpClient,
		URL:         provider.methodURL("streamGenerateContent") + "?alt=sse",
		Auth:        provider.authHeaders(),
		Resolver:    provider.resolver,
		SetHeaders:  provider.setHeaders,
		IdleTimeout: provider.streamIdleTimeout,
		Wrapped:     true,
		Classify:    provider.classifiedError,
	}
}

func (provider *Provider) emitSetupError(ctx context.Context, stream gemini.Stream, err error, events chan<- qgruntime.StreamEvent) {
	var statusErr *providerio.StatusError
	if errors.As(err, &statusErr) {
		providerio.SendEvent(ctx, events, qgruntime.StreamEvent{Type: qgruntime.StreamEventError, Error: statusErr.Message, Err: statusErr})
		return
	}
	stream.EmitSendError(ctx, err, events)
}

func (provider *Provider) ensureProject(ctx context.Context) (string, error) {
	provider.projectMu.Lock()
	defer provider.projectMu.Unlock()
	if provider.project != "" {
		return provider.project, nil
	}
	project, err := provider.discoverProject(ctx)
	if err != nil {
		return "", err
	}
	provider.project = project
	return project, nil
}

type clientMetadata struct {
	IDEType     string `json:"ideType"`
	Platform    string `json:"platform"`
	PluginType  string `json:"pluginType"`
	DuetProject string `json:"duetProject,omitempty"`
}

type loadCodeAssistRequest struct {
	CloudaicompanionProject string         `json:"cloudaicompanionProject,omitempty"`
	Metadata                clientMetadata `json:"metadata"`
}

type userTier struct {
	ID        string `json:"id"`
	IsDefault bool   `json:"isDefault"`
}

type ineligibleTier struct {
	ReasonMessage string `json:"reasonMessage"`
}

type loadCodeAssistResponse struct {
	CurrentTier             *userTier        `json:"currentTier"`
	AllowedTiers            []userTier       `json:"allowedTiers"`
	IneligibleTiers         []ineligibleTier `json:"ineligibleTiers"`
	CloudaicompanionProject string           `json:"cloudaicompanionProject"`
}

type onboardUserRequest struct {
	TierID                  string         `json:"tierId"`
	CloudaicompanionProject string         `json:"cloudaicompanionProject,omitempty"`
	Metadata                clientMetadata `json:"metadata"`
}

type onboardOperation struct {
	Done     bool `json:"done"`
	Response *struct {
		CloudaicompanionProject *struct {
			ID string `json:"id"`
		} `json:"cloudaicompanionProject"`
	} `json:"response"`
}

func (provider *Provider) discoverProject(ctx context.Context) (string, error) {
	metadata := clientMetadata{IDEType: "IDE_UNSPECIFIED", Platform: "PLATFORM_UNSPECIFIED", PluginType: "GEMINI"}
	loadMetadata := metadata
	loadMetadata.DuetProject = provider.envProject
	var loaded loadCodeAssistResponse
	if err := provider.call(ctx, "loadCodeAssist", loadCodeAssistRequest{
		CloudaicompanionProject: provider.envProject,
		Metadata:                loadMetadata,
	}, &loaded); err != nil {
		return "", err
	}
	if loaded.CurrentTier != nil {
		if project := strings.TrimSpace(loaded.CloudaicompanionProject); project != "" {
			return project, nil
		}
		if provider.envProject != "" {
			return provider.envProject, nil
		}
		return "", projectRequiredError(loaded.IneligibleTiers)
	}

	request := onboardUserRequest{TierID: onboardTierID(loaded.AllowedTiers), Metadata: metadata}
	if request.TierID != freeTierID {
		request.CloudaicompanionProject = provider.envProject
		request.Metadata.DuetProject = provider.envProject
	}
	for attempt := 1; ; attempt++ {
		var operation onboardOperation
		if err := provider.call(ctx, "onboardUser", request, &operation); err != nil {
			return "", err
		}
		if operation.Done {
			if operation.Response != nil && operation.Response.CloudaicompanionProject != nil {
				if project := strings.TrimSpace(operation.Response.CloudaicompanionProject.ID); project != "" {
					return project, nil
				}
			}
			if provider.envProject != "" {
				return provider.envProject, nil
			}
			return "", projectRequiredError(nil)
		}
		if attempt >= maxOnboardPolls {
			return "", errors.New("code assist onboarding did not finish; try again in a moment")
		}
		timer := time.NewTimer(provider.pollInterval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return "", ctx.Err()
		case <-timer.C:
		}
	}
}

func onboardTierID(tiers []userTier) string {
	for _, tier := range tiers {
		if tier.IsDefault && strings.TrimSpace(tier.ID) != "" {
			return tier.ID
		}
	}
	return legacyTierID
}

func projectRequiredError(ineligible []ineligibleTier) error {
	reasons := []string{}
	for _, tier := range ineligible {
		if reason := strings.TrimSpace(tier.ReasonMessage); reason != "" {
			reasons = append(reasons, reason)
		}
	}
	if len(reasons) > 0 {
		return fmt.Errorf("code assist is not available for this Google account: %s", strings.Join(reasons, "; "))
	}
	return errors.New("code assist needs a Google Cloud project for this account: set GOOGLE_CLOUD_PROJECT and retry")
}

func (provider *Provider) call(ctx context.Context, method string, payload any, out any) error {
	body, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("encode Code Assist %s request: %w", method, err)
	}
	response, err := providerio.SendWithAuthRetry(ctx, provider.httpClient, http.MethodPost, provider.methodURL(method), body,
		provider.authHeaders(), provider.resolver, provider.setHeaders, 0)
	if err != nil {
		return err
	}
	defer func() {
		_ = response.Body.Close()
	}()
	data, err := io.ReadAll(io.LimitReader(response.Body, 1<<20))
	if err != nil {
		return fmt.Errorf("read Code Assist %s response: %w", method, err)
	}
	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		return &providerio.StatusError{
			StatusCode: response.StatusCode,
			RetryAfter: providerio.RetryAfter(response),
			Message:    provider.classifiedError(response.StatusCode, gemini.ParseErrorMessage(data, response.Status)),
		}
	}
	if err := json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("decode Code Assist %s response: %w", method, err)
	}
	return nil
}

func (provider *Provider) methodURL(method string) string {
	return provider.baseURL + "/" + apiVersion + ":" + method
}

func (provider *Provider) authHeaders() providerio.AuthHeaders {
	return providerio.AuthHeaders{
		DefaultAuthHeader: "Authorization",
		DefaultAuthScheme: "Bearer",
		CustomHeaders:     provider.customHeaders,
	}
}

func (provider *Provider) setHeaders(request *http.Request) {
	request.Header.Set("Content-Type", "application/json")
	if provider.userAgent != "" {
		request.Header.Set("User-Agent", provider.userAgent)
	}
}

func (provider *Provider) classifiedError(statusCode int, message string) string {
	return providerio.ClassifiedErrorWithAuthHint(statusCode, message, providerio.OAuthAuthHint)
}

func newPromptID() string {
	var random [12]byte
	_, _ = rand.Read(random[:])
	return hex.EncodeToString(random[:])
}
