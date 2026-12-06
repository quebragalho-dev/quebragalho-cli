package tui

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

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
