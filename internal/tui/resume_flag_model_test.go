package tui

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"charm.land/bubbletea/v2"
	"github.com/quebragalho-dev/quebragalho-cli/internal/config"
	"github.com/quebragalho-dev/quebragalho-cli/internal/qgruntime"
	"github.com/quebragalho-dev/quebragalho-cli/internal/sessions"
	"github.com/quebragalho-dev/quebragalho-cli/internal/tools"
)

func TestResumeKeepsFlagModelUntilTheNextResume(t *testing.T) {
	t.Setenv(config.ActiveProviderEnv, "")
	const flagModel, recorded = "deepseek-v4.1-flash", "muse-spark-1.3-contributor"
	store := testSessionStore(t)
	oldProvider := &scriptedProvider{scripts: textScripts("answer on old")}
	var liveProvider *scriptedProvider
	var built []config.ProviderProfile
	newProviderStub := func(p config.ProviderProfile) (qgruntime.Provider, error) {
		built = append(built, p)
		if liveProvider != nil {
			return liveProvider, nil
		}
		return oldProvider, nil
	}
	mkModel := func(provider *scriptedProvider) model {
		return newModel(context.Background(), Options{
			Cwd:                  t.TempDir(),
			ProviderName:         "test",
			ModelName:            flagModel,
			Provider:             provider,
			Registry:             tools.NewRegistry(),
			SessionStore:         store,
			ProviderProfile:      config.ProviderProfile{Name: "test", APIKey: "test-key"},
			NewProvider:          newProviderStub,
			ResumeKeepsFlagModel: true,
		})
	}
	sessionRecordedUnder := func(recordedModel string) string {
		t.Helper()
		m := mkModel(oldProvider)
		m = runTextTurn(t, m, "hi")
		raw, err := os.ReadFile(filepath.Join(store.RootDir, m.activeSession.SessionID, sessions.ContinuationFile))
		if err != nil {
			t.Fatal(err)
		}
		var snap sessions.ContinuationSnapshot
		if err := json.Unmarshal(raw, &snap); err != nil {
			t.Fatal(err)
		}
		snap.ModelID = recordedModel
		if err := store.WriteContinuation(snap); err != nil {
			t.Fatal(err)
		}
		return m.activeSession.SessionID
	}
	flagSession := sessionRecordedUnder(recorded)
	otherSession := sessionRecordedUnder(recorded)

	liveProvider = &scriptedProvider{scripts: textScripts("answer on new")}
	fresh := mkModel(liveProvider)
	fresh, _ = fresh.handleResumeCommand(flagSession)
	if !fresh.resumedExact || fresh.reconstructedResume {
		t.Fatal("the flag-model resume must be exact")
	}
	if fresh.modelName != flagModel {
		t.Fatalf("modelName = %q, want the flag model %q kept over the snapshot's", fresh.modelName, flagModel)
	}
	if len(built) != 0 {
		t.Fatalf("the provider must not be rebuilt for the recorded model, got %#v", built)
	}
	if !transcriptContains(fresh.transcript, "sessão retomada no modelo "+flagModel+" (de --model), em vez do modelo gravado "+recorded) {
		t.Fatalf("the resume must say which model won over the recorded one, got:\n%s", transcriptText(fresh.transcript))
	}
	fresh = runTextTurn(t, fresh, "and then?")
	if len(liveProvider.requests) != 1 || !requestContains(liveProvider.requests[0], "answer on old") {
		t.Fatalf("the resumed turn must carry the prior answer through the flag model's provider, got %d request(s)", len(liveProvider.requests))
	}

	fresh, _ = fresh.handleResumeCommand(otherSession)
	if fresh.modelName != recorded || len(built) != 1 || built[0].Model != recorded {
		t.Fatalf("a later in-TUI /resume must restore the recorded model again: modelName = %q built = %#v", fresh.modelName, built)
	}
}

func TestResumeKeepsFlagModelOnlyForTheStartupAttempt(t *testing.T) {
	t.Setenv(config.ActiveProviderEnv, "")
	const flagModel, recorded = "deepseek-v4.1-flash", "muse-spark-1.3-contributor"
	cwd := t.TempDir()
	store := testSessionStore(t)
	oldProvider := &scriptedProvider{scripts: textScripts("answer on old")}
	var built []config.ProviderProfile
	mkModel := func(modelName string, keepsFlagModel bool) model {
		return newModel(context.Background(), Options{
			Cwd:             cwd,
			ProviderName:    "test",
			ModelName:       modelName,
			Provider:        oldProvider,
			Registry:        tools.NewRegistry(),
			SessionStore:    store,
			ProviderProfile: config.ProviderProfile{Name: "test", APIKey: "test-key"},
			NewProvider: func(p config.ProviderProfile) (qgruntime.Provider, error) {
				built = append(built, p)
				return oldProvider, nil
			},
			ResumeKeepsFlagModel: keepsFlagModel,
		})
	}
	choose := func(m model) model {
		updated, _ := m.choosePicker()
		return updated.(model)
	}
	m := mkModel(recorded, false)
	m = runTextTurn(t, m, "hi")
	sessionID := m.activeSession.SessionID

	for _, attempt := range []struct {
		name string
		run  func(model) model
	}{
		{"startup picker choice", choose},
		{"startup picker dismissed", func(m model) model {
			updated, _ := m.Update(testKey(tea.KeyEsc))
			return updated.(model)
		}},
		{"startup resume refused", func(m model) model {
			m.picker.items = []pickerItem{{Value: "sess_missing_nope"}}
			return choose(m)
		}},
	} {
		t.Run(attempt.name, func(t *testing.T) {
			built = nil
			fresh, opened := mkModel(flagModel, true).openSessionPicker()
			if !opened {
				t.Fatal("the startup --resume picker must open")
			}
			fresh = attempt.run(fresh)
			if fresh.modelName != flagModel || len(built) != 0 || fresh.picker != nil {
				t.Fatalf("after the startup attempt: modelName = %q with %d rebuild(s), picker closed = %v; want the flag model %q untouched", fresh.modelName, len(built), fresh.picker == nil, flagModel)
			}
			var notice string
			fresh, notice = fresh.handleResumeCommand(sessionID)
			if notice != "" || !fresh.resumedExact {
				t.Fatalf("the later resume must be exact, notice = %q", notice)
			}
			if fresh.modelName != recorded || len(built) != 1 || built[0].Model != recorded {
				t.Fatalf("a resume after the startup attempt must restore the recorded model: modelName = %q built = %#v", fresh.modelName, built)
			}
		})
	}
}

func TestResumeDropsTheWireRecordedOnAnotherProvider(t *testing.T) {
	t.Setenv(config.ActiveProviderEnv, "")
	const flagModel = "deepseek-v4.1-flash"
	store := testSessionStore(t)
	oldProvider := &scriptedProvider{scripts: textScripts("answer on old")}
	mkModel := func(providerName string, keepsFlagModel bool, configPath string) model {
		return newModel(context.Background(), Options{
			Cwd:                  t.TempDir(),
			ProviderName:         providerName,
			ModelName:            flagModel,
			Provider:             oldProvider,
			Registry:             tools.NewRegistry(),
			SessionStore:         store,
			ProviderProfile:      config.ProviderProfile{Name: providerName, APIKey: "test-key"},
			ResumeKeepsFlagModel: keepsFlagModel,
			UserConfigPath:       configPath,
		})
	}
	m := mkModel("provider-a", false, "")
	m = runTextTurn(t, m, "hi")
	sessionID := m.activeSession.SessionID
	raw, err := os.ReadFile(filepath.Join(store.RootDir, sessionID, sessions.ContinuationFile))
	if err != nil {
		t.Fatal(err)
	}
	var snap sessions.ContinuationSnapshot
	if err := json.Unmarshal(raw, &snap); err != nil {
		t.Fatal(err)
	}
	for index := range snap.Messages {
		snap.Messages[index].Reasoning = []qgruntime.ReasoningBlock{{Provider: "provider-a", Type: "thinking", Text: "because", Signature: "sig-from-provider-a"}}
	}
	if err := store.WriteContinuation(snap); err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(t.TempDir(), "config.json")
	otherProvider := `{"activeProvider":"provider-b","providers":[{"name":"provider-b","apiKey":"k"}]}`
	if err := os.WriteFile(configPath, []byte(otherProvider), 0o600); err != nil {
		t.Fatal(err)
	}

	for _, testCase := range []struct {
		name           string
		provider       string
		keepsFlagModel bool
		configPath     string
		wantReasoning  bool
	}{
		{"same provider keeps the wire", "provider-a", true, "", true},
		{"flag model on another provider", "provider-b", true, "", false},
		{"distinct case-variant provider", "Provider-A", true, "", false},
		{"recorded provider gone", "provider-b", false, configPath, false},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			fresh, notice := mkModel(testCase.provider, testCase.keepsFlagModel, testCase.configPath).handleResumeCommand(sessionID)
			if notice != "" || !fresh.resumedExact {
				t.Fatalf("the resume must be exact, notice = %q", notice)
			}
			if fresh.modelName != flagModel {
				t.Fatalf("modelName = %q, want the flag model %q", fresh.modelName, flagModel)
			}
			reasoning, answer := false, false
			for _, message := range fresh.continuation.messages {
				reasoning = reasoning || len(message.Reasoning) > 0
				answer = answer || strings.Contains(message.Content, "answer on old")
			}
			if reasoning != testCase.wantReasoning || !answer {
				t.Fatalf("reasoning kept = %v, answer kept = %v; want %v and true", reasoning, answer, testCase.wantReasoning)
			}
		})
	}
}
