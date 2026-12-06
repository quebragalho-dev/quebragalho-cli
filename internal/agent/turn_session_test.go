package agent

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/quebragalho-dev/quebragalho-cli/internal/qgruntime"
	"github.com/quebragalho-dev/quebragalho-cli/internal/tools"
)

type fakeTurnSession struct {
	inner    Provider
	prewarms int
	streams  int
	closes   int
	closeErr error
}

func (s *fakeTurnSession) Prewarm(context.Context) error { s.prewarms++; return nil }

func (s *fakeTurnSession) Stream(ctx context.Context, request qgruntime.CompletionRequest) (<-chan qgruntime.StreamEvent, error) {
	s.streams++
	return s.inner.StreamCompletion(ctx, request)
}

func (s *fakeTurnSession) Compact(context.Context, qgruntime.CompletionRequest) ([]qgruntime.Message, error) {
	return nil, qgruntime.ErrCompactionUnsupported
}

func (s *fakeTurnSession) Close() error { s.closes++; return s.closeErr }

type fakeTurnSessionProvider struct {
	session *fakeTurnSession
	openErr error
	opens   int
}

func (p *fakeTurnSessionProvider) OpenTurnSession(context.Context) (qgruntime.TurnSession, error) {
	p.opens++
	if p.openErr != nil {
		return nil, p.openErr
	}
	return p.session, nil
}

func (p *fakeTurnSessionProvider) Capabilities() qgruntime.ProviderCapabilities {
	return qgruntime.ProviderCapabilities{}
}

func singleAnswerTurns(answer string) [][]qgruntime.StreamEvent {
	return [][]qgruntime.StreamEvent{{
		{Type: qgruntime.StreamEventText, Content: answer},
		{Type: qgruntime.StreamEventDone},
	}}
}

func TestRunOpenTurnSessionFailureSurfaces(t *testing.T) {
	positional := &mockProvider{turns: singleAnswerTurns("never reached")}
	tsp := &fakeTurnSessionProvider{openErr: errors.New("handshake refused")}

	_, err := Run(context.Background(), "go", positional, Options{
		MaxTurns:            2,
		TurnSessionProvider: tsp,
	})
	if err == nil {
		t.Fatal("expected an error from a failed session open")
	}
	if !strings.Contains(err.Error(), "open turn session") || !strings.Contains(err.Error(), "handshake refused") {
		t.Fatalf("expected a wrapped open-turn-session error, got %v", err)
	}
	if len(positional.requests) != 0 {
		t.Fatalf("expected no provider request after a failed open, got %d", len(positional.requests))
	}
	if tsp.opens != 1 {
		t.Fatalf("expected exactly one open attempt, got %d", tsp.opens)
	}
}

func TestRunCloseFailureIsSafe(t *testing.T) {
	inner := &mockProvider{turns: singleAnswerTurns("done")}
	session := &fakeTurnSession{inner: inner, closeErr: errors.New("close blew up")}
	tsp := &fakeTurnSessionProvider{session: session}

	result, err := Run(context.Background(), "go", inner, Options{
		MaxTurns:            2,
		TurnSessionProvider: tsp,
	})
	if err != nil {
		t.Fatalf("expected Close failure to be swallowed, got %v", err)
	}
	if result.FinalAnswer != "done" {
		t.Fatalf("expected normal result despite Close error, got %q", result.FinalAnswer)
	}
	if session.closes != 1 {
		t.Fatalf("expected exactly one Close at teardown, got %d", session.closes)
	}
}

func TestRunStreamsThroughTurnSession(t *testing.T) {
	inner := &mockProvider{turns: singleAnswerTurns("via session")}
	session := &fakeTurnSession{inner: inner}
	tsp := &fakeTurnSessionProvider{session: session}

	positional := &mockProvider{turns: singleAnswerTurns("wrong path")}

	result, err := Run(context.Background(), "go", positional, Options{
		MaxTurns:            2,
		TurnSessionProvider: tsp,
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.FinalAnswer != "via session" {
		t.Fatalf("expected the session-backed answer, got %q", result.FinalAnswer)
	}
	if len(positional.requests) != 0 {
		t.Fatalf("expected the positional provider to be bypassed, got %d requests", len(positional.requests))
	}
	if session.streams == 0 || session.streams != len(inner.requests) {
		t.Fatalf("expected every request to flow through the session: streams=%d inner=%d", session.streams, len(inner.requests))
	}
	if session.prewarms != 1 {
		t.Fatalf("expected exactly one prewarm, got %d", session.prewarms)
	}
	if session.closes != 1 {
		t.Fatalf("expected exactly one close, got %d", session.closes)
	}
}

func TestRunDefaultTurnSessionMatchesRawProvider(t *testing.T) {
	run := func(explicit bool) (Result, *mockProvider) {
		provider := &mockProvider{turns: escalateThenAnswerTurns("identical")}
		registry := tools.NewRegistry()
		registry.Register(escalatingTool{target: ""})
		options := Options{Registry: registry, MaxTurns: 4}
		if explicit {
			options.TurnSessionProvider = qgruntime.NewProviderTurnSessionProvider(provider, qgruntime.ProviderCapabilities{})
		}
		result, err := Run(context.Background(), "go", provider, options)
		if err != nil {
			t.Fatal(err)
		}
		return result, provider
	}

	defaultResult, defaultProvider := run(false)
	explicitResult, explicitProvider := run(true)

	if defaultResult.FinalAnswer != explicitResult.FinalAnswer {
		t.Fatalf("final answers diverged: default=%q explicit=%q", defaultResult.FinalAnswer, explicitResult.FinalAnswer)
	}
	if defaultResult.Turns != explicitResult.Turns {
		t.Fatalf("turn counts diverged: default=%d explicit=%d", defaultResult.Turns, explicitResult.Turns)
	}
	if len(defaultProvider.requests) != len(explicitProvider.requests) {
		t.Fatalf("request counts diverged: default=%d explicit=%d", len(defaultProvider.requests), len(explicitProvider.requests))
	}
}

func TestRunModelSwitchClosesSessionAndContinues(t *testing.T) {
	registry := tools.NewRegistry()
	registry.Register(escalatingTool{target: "claude-opus-4.1"})

	firstInner := &mockProvider{turns: escalateThenAnswerTurns("unused")}
	firstSession := &fakeTurnSession{inner: firstInner}
	tsp := &fakeTurnSessionProvider{session: firstSession}

	secondProvider := &mockProvider{turns: singleAnswerTurns("answered after switch")}

	result, err := Run(context.Background(), "go", firstInner, Options{
		Registry:            registry,
		Model:               "claude-sonnet-4.5",
		MaxTurns:            4,
		TurnSessionProvider: tsp,
		ModelSwitcher: func(_ context.Context, _ string) (Provider, error) {
			return secondProvider, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.FinalAnswer != "answered after switch" {
		t.Fatalf("expected the post-switch answer, got %q", result.FinalAnswer)
	}
	if firstSession.streams != 1 {
		t.Fatalf("expected the original session to stream exactly the escalation turn, got %d", firstSession.streams)
	}
	if firstSession.closes != 1 {
		t.Fatalf("expected the swap to close the original session exactly once, got %d", firstSession.closes)
	}
	if len(secondProvider.requests) != 1 {
		t.Fatalf("expected the post-switch turn on the new provider, got %d requests", len(secondProvider.requests))
	}
}

func TestRunModelSessionSwitcherCarriesOptimizedSession(t *testing.T) {
	registry := tools.NewRegistry()
	registry.Register(escalatingTool{target: "claude-opus-4.1"})

	firstInner := &mockProvider{turns: escalateThenAnswerTurns("unused")}
	firstSession := &fakeTurnSession{inner: firstInner}
	initial := &fakeTurnSessionProvider{session: firstSession}

	switchedInner := &mockProvider{turns: singleAnswerTurns("answered on the switched session")}
	switchedSession := &fakeTurnSession{inner: switchedInner}
	switched := &fakeTurnSessionProvider{session: switchedSession}

	var switchedTo string
	legacyCalled := false
	result, err := Run(context.Background(), "go", firstInner, Options{
		Registry:            registry,
		Model:               "claude-sonnet-4.5",
		MaxTurns:            4,
		TurnSessionProvider: initial,
		ModelSessionSwitcher: func(_ context.Context, modelID string) (qgruntime.TurnSessionProvider, error) {
			switchedTo = modelID
			return switched, nil
		},
		ModelSwitcher: func(_ context.Context, _ string) (Provider, error) {
			legacyCalled = true
			return nil, errors.New("legacy switcher must not be consulted")
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.FinalAnswer != "answered on the switched session" {
		t.Fatalf("expected the switched session's answer, got %q", result.FinalAnswer)
	}
	if switchedTo != "claude-opus-4.1" {
		t.Fatalf("expected switch to claude-opus-4.1, got %q", switchedTo)
	}
	if legacyCalled {
		t.Fatal("legacy ModelSwitcher was consulted despite ModelSessionSwitcher being set")
	}
	if switched.opens != 1 {
		t.Fatalf("expected exactly one open of the switched provider, got %d", switched.opens)
	}
	if switchedSession.streams != 1 || len(switchedInner.requests) != 1 {
		t.Fatalf("expected the switched session to stream the post-switch turn, streams=%d inner=%d", switchedSession.streams, len(switchedInner.requests))
	}
	if switchedSession.prewarms != 1 {
		t.Fatalf("expected the switched session to be prewarmed exactly once, got %d", switchedSession.prewarms)
	}
	if switchedSession.closes != 1 {
		t.Fatalf("expected the switched session to be closed exactly once at teardown, got %d", switchedSession.closes)
	}
	if firstSession.streams != 1 || firstSession.closes != 1 {
		t.Fatalf("expected the original session to end at the swap (streams=%d closes=%d)", firstSession.streams, firstSession.closes)
	}
}

func TestRunModelSessionSwitcherOpenFailureIsNonFatal(t *testing.T) {
	registry := tools.NewRegistry()
	registry.Register(escalatingTool{target: "claude-opus-4.1"})

	inner := &mockProvider{turns: escalateThenAnswerTurns("recovered after failed open")}
	session := &fakeTurnSession{inner: inner}
	failingOpen := &fakeTurnSessionProvider{openErr: errors.New("switched handshake refused")}

	result, err := Run(context.Background(), "go", inner, Options{
		Registry:            registry,
		Model:               "claude-sonnet-4.5",
		MaxTurns:            4,
		TurnSessionProvider: &fakeTurnSessionProvider{session: session},
		ModelSessionSwitcher: func(_ context.Context, _ string) (qgruntime.TurnSessionProvider, error) {
			return failingOpen, nil
		},
	})
	if err != nil {
		t.Fatalf("expected a failed swap open to be non-fatal, got %v", err)
	}
	if result.FinalAnswer != "recovered after failed open" {
		t.Fatalf("expected the run to recover on the original session, got %q", result.FinalAnswer)
	}
	if failingOpen.opens != 1 {
		t.Fatalf("expected exactly one open attempt on the switched provider, got %d", failingOpen.opens)
	}
	if session.streams != 2 || session.closes != 1 {
		t.Fatalf("expected the original session to serve both turns and close once (streams=%d closes=%d)", session.streams, session.closes)
	}
	var sawNote bool
	for _, message := range inner.requests[1].Messages {
		if message.Role == qgruntime.MessageRoleUser && strings.Contains(strings.ToLower(message.Content), "could not switch") {
			sawNote = true
		}
	}
	if !sawNote {
		t.Fatalf("expected a switch-failure note on the next turn, messages: %+v", inner.requests[1].Messages)
	}
}

func TestRunModelSessionSwitcherErrorIsNonFatal(t *testing.T) {
	registry := tools.NewRegistry()
	registry.Register(escalatingTool{target: "claude-opus-4.1"})

	inner := &mockProvider{turns: escalateThenAnswerTurns("recovered on original session")}
	session := &fakeTurnSession{inner: inner}

	result, err := Run(context.Background(), "go", inner, Options{
		Registry:            registry,
		Model:               "claude-sonnet-4.5",
		MaxTurns:            4,
		TurnSessionProvider: &fakeTurnSessionProvider{session: session},
		ModelSessionSwitcher: func(_ context.Context, _ string) (qgruntime.TurnSessionProvider, error) {
			return nil, errors.New("session build blew up")
		},
	})
	if err != nil {
		t.Fatalf("expected session-switcher error to be non-fatal, got %v", err)
	}
	if result.FinalAnswer != "recovered on original session" {
		t.Fatalf("expected the run to recover on the original session, got %q", result.FinalAnswer)
	}
	if session.streams != 2 || session.closes != 1 {
		t.Fatalf("expected the original session to serve both turns and close once (streams=%d closes=%d)", session.streams, session.closes)
	}
	var sawNote bool
	for _, request := range inner.requests[1].Messages {
		if request.Role == qgruntime.MessageRoleUser && strings.Contains(strings.ToLower(request.Content), "could not switch") {
			sawNote = true
		}
	}
	if !sawNote {
		t.Fatalf("expected a non-fatal switch-failure note on the next turn, messages: %+v", inner.requests[1].Messages)
	}
}
