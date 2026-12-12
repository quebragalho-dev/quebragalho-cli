package openai

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/quebragalho-dev/quebragalho-cli/internal/providercatalog"
	"github.com/quebragalho-dev/quebragalho-cli/internal/providers/providerio"
	"github.com/quebragalho-dev/quebragalho-cli/internal/qgruntime"
)

const (
	codexDefaultOriginator = "codex_cli_rs"
	codexAccountHeader     = "chatgpt-account-id"
	codexOriginatorHeader  = "originator"
	codexBetaHeader        = "OpenAI-Beta"
	codexBetaValue         = "responses=experimental"
)

type CodexOptions struct {
	Options
	AccountID string
}

type CodexProvider struct {
	inner          *Provider
	userAgent      string
	accountID      string
	sessionHeaders []providerio.SessionHeader
}

func NewCodexProvider(options CodexOptions) (*CodexProvider, error) {
	openaiOptions := options.Options
	if strings.TrimSpace(openaiOptions.BaseURL) == "" {
		openaiOptions.BaseURL = providercatalog.ChatGPTCodexBaseURL
	}
	inner, err := New(openaiOptions)
	if err != nil {
		return nil, fmt.Errorf("openai codex provider: %w", err)
	}
	inner.endpoint = inner.baseURL + "/responses"
	userAgent := strings.TrimSpace(openaiOptions.UserAgent)
	if userAgent == "" {
		userAgent = codexDefaultOriginator
	}
	return &CodexProvider{
		inner:     inner,
		userAgent: userAgent,
		accountID: strings.TrimSpace(options.AccountID),
		sessionHeaders: []providerio.SessionHeader{
			providerio.NewSessionHeader("session_id"),
			providerio.NewSessionHeader("conversation_id"),
		},
	}, nil
}

func (p *CodexProvider) StreamCompletion(ctx context.Context, request qgruntime.CompletionRequest) (<-chan qgruntime.StreamEvent, error) {
	responsesReq, err := p.buildResponsesRequest(request)
	if err != nil {
		return nil, fmt.Errorf("encode codex request: %w", err)
	}
	body, err := json.Marshal(responsesReq)
	if err != nil {
		return nil, fmt.Errorf("encode codex request: %w", err)
	}
	events := make(chan qgruntime.StreamEvent, 16)
	go func() {
		defer close(events)
		p.streamResponses(ctx, body, request.PromptCacheKey, events)
	}()
	return events, nil
}

func (p *CodexProvider) injectCodexHeaders(req *http.Request) {
	req.Header.Set(codexOriginatorHeader, codexDefaultOriginator)
	if p.accountID != "" {
		req.Header.Set(codexAccountHeader, p.accountID)
	}
	req.Header.Set("User-Agent", p.userAgent)
}

func (p *CodexProvider) applyRequestHeaders(req *http.Request, sessionID string) {
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream")
	req.Header.Set(codexBetaHeader, codexBetaValue)
	for _, header := range p.sessionHeaders {
		header.Apply(req, sessionID)
	}
	p.injectCodexHeaders(req)
}
