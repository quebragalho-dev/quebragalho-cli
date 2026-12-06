package qgruntime

import (
	"context"
	"errors"
)

type ProviderCapabilities struct {
	Model               string
	ContextWindow       int
	MaxOutputTokens     int
	SupportsVision      bool
	SupportsReasoning   bool
	SupportsPromptCache bool
	ReasoningEfforts    []string
	NativeCompaction    bool
}

var ErrCompactionUnsupported = errors.New("qgruntime: native compaction unsupported")

type TurnSession interface {
	Prewarm(ctx context.Context) error

	Stream(ctx context.Context, request CompletionRequest) (<-chan StreamEvent, error)

	Compact(ctx context.Context, request CompletionRequest) ([]Message, error)

	Close() error
}

type TurnSessionProvider interface {
	OpenTurnSession(ctx context.Context) (TurnSession, error)

	Capabilities() ProviderCapabilities
}

func NewProviderTurnSessionProvider(provider Provider, caps ProviderCapabilities) TurnSessionProvider {
	return providerTurnSessionProvider{provider: provider, caps: caps}
}

type providerTurnSessionProvider struct {
	provider Provider
	caps     ProviderCapabilities
}

func (d providerTurnSessionProvider) OpenTurnSession(context.Context) (TurnSession, error) {
	return providerTurnSession{provider: d.provider}, nil
}

func (d providerTurnSessionProvider) Capabilities() ProviderCapabilities {
	return d.caps
}

type providerTurnSession struct {
	provider Provider
}

func (s providerTurnSession) Prewarm(context.Context) error { return nil }

func (s providerTurnSession) Stream(ctx context.Context, request CompletionRequest) (<-chan StreamEvent, error) {
	return s.provider.StreamCompletion(ctx, request)
}

func (s providerTurnSession) Compact(context.Context, CompletionRequest) ([]Message, error) {
	return nil, ErrCompactionUnsupported
}

func (s providerTurnSession) Close() error { return nil }
