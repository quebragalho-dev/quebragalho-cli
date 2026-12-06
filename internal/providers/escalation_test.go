package providers

import (
	"context"
	"errors"
	"testing"

	"github.com/quebragalho-dev/quebragalho-cli/internal/config"
	"github.com/quebragalho-dev/quebragalho-cli/internal/qgruntime"
)

type escalationStubProvider struct{ model string }

func (escalationStubProvider) Name() string { return "stub" }

func (escalationStubProvider) StreamCompletion(context.Context, qgruntime.CompletionRequest) (<-chan qgruntime.StreamEvent, error) {
	ch := make(chan qgruntime.StreamEvent)
	close(ch)
	return ch, nil
}

func TestEscalationSwitchersKeepTheProfileAndReplaceOnlyTheModel(t *testing.T) {
	profile := config.ProviderProfile{Name: "acme", Model: "small", BaseURL: "https://acme.test", APIKey: "sk-live"}
	var asked config.ProviderProfile
	switcher, _ := EscalationSwitchers(profile, escalationStubProvider{}, func(p config.ProviderProfile) (qgruntime.Provider, error) {
		asked = p
		return escalationStubProvider{model: p.Model}, nil
	}, nil)
	if switcher == nil {
		t.Fatal("no model switcher was built for a run that opted into escalation")
	}
	if _, err := switcher(context.Background(), "large"); err != nil {
		t.Fatalf("switch: %v", err)
	}
	if asked.Model != "large" {
		t.Errorf("escalated to model %q, want large", asked.Model)
	}
	if asked.BaseURL != profile.BaseURL || asked.APIKey != profile.APIKey || asked.Name != profile.Name {
		t.Errorf("the escalated profile lost the run's provider identity: %+v", asked)
	}
}

func TestEscalationSwitchersDoNotReportASwitchThatDidNotHappen(t *testing.T) {
	switched := []string{}
	switcher, _ := EscalationSwitchers(
		config.ProviderProfile{Model: "small"}, escalationStubProvider{},
		func(config.ProviderProfile) (qgruntime.Provider, error) { return nil, nil },
		func(modelID string) { switched = append(switched, modelID) },
	)
	provider, err := switcher(context.Background(), "large")
	if err != nil {
		t.Fatalf("a nil provider is not an error: %v", err)
	}
	if provider != nil {
		t.Errorf("provider = %v, want nil", provider)
	}
	if len(switched) != 0 {
		t.Errorf("onSwitch fired for a swap that never happened: %v", switched)
	}
}

func TestEscalationSwitchersReportProviderErrors(t *testing.T) {
	want := errors.New("no credential for that model")
	switched := []string{}
	switcher, _ := EscalationSwitchers(
		config.ProviderProfile{Model: "small"}, escalationStubProvider{},
		func(config.ProviderProfile) (qgruntime.Provider, error) { return nil, want },
		func(modelID string) { switched = append(switched, modelID) },
	)
	if _, err := switcher(context.Background(), "large"); !errors.Is(err, want) {
		t.Errorf("err = %v, want %v", err, want)
	}
	if len(switched) != 0 {
		t.Errorf("onSwitch fired for a failed switch: %v", switched)
	}
}

func TestEscalationSwitchersReportARealSwitch(t *testing.T) {
	switched := []string{}
	switcher, _ := EscalationSwitchers(
		config.ProviderProfile{Model: "small"}, escalationStubProvider{},
		func(p config.ProviderProfile) (qgruntime.Provider, error) {
			return escalationStubProvider{model: p.Model}, nil
		},
		func(modelID string) { switched = append(switched, modelID) },
	)
	if _, err := switcher(context.Background(), "large"); err != nil {
		t.Fatalf("switch: %v", err)
	}
	if len(switched) != 1 || switched[0] != "large" {
		t.Errorf("onSwitch recorded %v, want one switch to large", switched)
	}
}

func TestEscalationSwitchersOmitTheSessionSwitcherForAnUnoptimizedStart(t *testing.T) {
	_, sessionSwitcher := EscalationSwitchers(
		config.ProviderProfile{Name: "acme", Model: "small"}, escalationStubProvider{},
		func(p config.ProviderProfile) (qgruntime.Provider, error) { return escalationStubProvider{}, nil },
		nil,
	)
	if sessionSwitcher != nil {
		t.Error("a run that did not start with optimized turn sessions was given a session switcher")
	}
}

func TestEscalationSwitchersRequireAProviderFactory(t *testing.T) {
	switcher, sessionSwitcher := EscalationSwitchers(config.ProviderProfile{}, escalationStubProvider{}, nil, nil)
	if switcher != nil || sessionSwitcher != nil {
		t.Error("switchers were built without a provider factory to build providers with")
	}
}
