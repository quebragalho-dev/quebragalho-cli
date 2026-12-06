package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/quebragalho-dev/quebragalho-cli/internal/agent"
	"github.com/quebragalho-dev/quebragalho-cli/internal/config"
	"github.com/quebragalho-dev/quebragalho-cli/internal/qgruntime"
	"github.com/quebragalho-dev/quebragalho-cli/internal/sessions"
	"github.com/quebragalho-dev/quebragalho-cli/internal/tui"
)

const rootFlagModel = "deepseek-v4.1-flash"

func configHonoringModelOverride(overrides config.Overrides) config.ResolvedConfig {
	resolved := usableResolvedConfig(3)
	if overrides.Provider.Model != "" {
		resolved.Provider.Model = overrides.Provider.Model
	}
	return resolved
}

func TestRootModelFlagReachesTheInteractiveTUI(t *testing.T) {
	for _, testCase := range []struct {
		name string
		args []string
		want agent.PermissionMode
	}{
		{"ask", []string{"-m", rootFlagModel}, agent.PermissionModeAsk},
		{"ask, inline", []string{"--model=" + rootFlagModel}, agent.PermissionModeAsk},
		{"unsafe, flag first", []string{"-m", rootFlagModel, "--dangerously-skip-permissions"}, agent.PermissionModeUnsafe},
		{"unsafe, flag last", []string{"--dangerously-skip-permissions", "--model=" + rootFlagModel}, agent.PermissionModeUnsafe},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			options := captureTUIOptions(t, testCase.args...)
			if options.ModelName != rootFlagModel {
				t.Fatalf("ModelName = %q, want the flag model %q", options.ModelName, rootFlagModel)
			}
			if options.PermissionMode != testCase.want {
				t.Fatalf("PermissionMode = %q, want %q", options.PermissionMode, testCase.want)
			}
			if options.ResumeKeepsFlagModel {
				t.Error("ResumeKeepsFlagModel must stay off without a startup resume")
			}
		})
	}
}

func TestRootModelFlagWithAResumeAsksTheTUIToKeepTheFlagModel(t *testing.T) {
	isolateCLIUserState(t)
	cwd := t.TempDir()
	store := resumeTestStore(t, cwd)
	for _, testCase := range []struct {
		name       string
		args       []string
		wantID     string
		wantPicker bool
	}{
		{"continue id", []string{"-m", rootFlagModel, "--continue", "sess_ok_1"}, "sess_ok_1", false},
		{"resume picker", []string{"-m", rootFlagModel, "--resume"}, "", true},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			var stderr bytes.Buffer
			var launched tui.Options
			exitCode := runWithDeps(testCase.args, &bytes.Buffer{}, &stderr, appDeps{
				getwd: func() (string, error) { return cwd, nil },
				resolveConfig: func(_ string, overrides config.Overrides) (config.ResolvedConfig, error) {
					return configHonoringModelOverride(overrides), nil
				},
				newSessionStore: func() *sessions.Store { return store },
				runTUI: func(_ context.Context, options tui.Options) int {
					launched = options
					return exitSuccess
				},
			})
			if exitCode != exitSuccess {
				t.Fatalf("exit = %d, stderr = %s", exitCode, stderr.String())
			}
			if launched.ResumeSessionID != testCase.wantID || launched.ShowResumePicker != testCase.wantPicker {
				t.Fatalf("ResumeSessionID = %q ShowResumePicker = %v", launched.ResumeSessionID, launched.ShowResumePicker)
			}
			if launched.ModelName != rootFlagModel {
				t.Fatalf("ModelName = %q, want the flag model %q", launched.ModelName, rootFlagModel)
			}
			if !launched.ResumeKeepsFlagModel {
				t.Fatal("ResumeKeepsFlagModel = false: the startup resume does not know the model was requested explicitly")
			}
		})
	}
}

func TestRootModelFlagIsRejectedBeforeASubcommand(t *testing.T) {
	isolateCLIUserState(t)
	for _, args := range [][]string{
		{"-m", rootFlagModel, "version"},
		{"-m", rootFlagModel, "completions", "bash"},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			launched := false
			exitCode := runWithDeps(args, &stdout, &stderr, appDeps{
				getwd:  func() (string, error) { return t.TempDir(), nil },
				runTUI: func(context.Context, tui.Options) int { launched = true; return exitSuccess },
			})
			if exitCode == exitSuccess || launched {
				t.Fatalf("exit = %d launched = %v: the flag was discarded instead of rejected", exitCode, launched)
			}
			if !strings.Contains(stderr.String(), "--model na raiz serve só para o TUI interativo") {
				t.Fatalf("stderr does not name the flag: %s", stderr.String())
			}
		})
	}
}

func TestRootModelFlagLeavesTheUserConfigUntouched(t *testing.T) {
	profile := config.ProviderProfile{
		Name:         "qg",
		CatalogID:    "qg",
		ProviderKind: config.ProviderKindOpenAICompatible,
		BaseURL:      "https://api.quebragalho.dev/v1",
		Model:        "muse-spark-1.3-contributor",
		APIKeyStored: true,
	}
	for _, testCase := range []struct {
		name string
		file config.FileConfig
	}{
		{"active provider set", config.FileConfig{ActiveProvider: "qg", Providers: []config.ProviderProfile{profile}}},
		{"single provider without active provider", config.FileConfig{Providers: []config.ProviderProfile{profile}}},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			isolateCLIUserState(t)
			seeded, err := json.Marshal(testCase.file)
			if err != nil {
				t.Fatal(err)
			}
			configPath, err := config.DefaultUserConfigPath()
			if err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(filepath.Dir(configPath), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(configPath, seeded, 0o600); err != nil {
				t.Fatal(err)
			}
			var stderr bytes.Buffer
			var launched tui.Options
			exitCode := runWithDeps([]string{"-m", rootFlagModel}, &bytes.Buffer{}, &stderr, appDeps{
				getwd: func() (string, error) { return t.TempDir(), nil },
				newProvider: func(config.ProviderProfile) (qgruntime.Provider, error) {
					return cliFakeProvider{}, nil
				},
				runTUI: func(_ context.Context, options tui.Options) int {
					launched = options
					return exitSuccess
				},
			})
			if exitCode != exitSuccess {
				t.Fatalf("exit = %d, want 0: %s", exitCode, stderr.String())
			}
			if launched.ModelName != rootFlagModel {
				t.Fatalf("ModelName = %q, want the flag model %q", launched.ModelName, rootFlagModel)
			}
			after, err := os.ReadFile(configPath)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(after, seeded) {
				t.Fatalf("the model flag rewrote config.json:\n before: %s\n  after: %s", seeded, after)
			}
		})
	}
}

func TestRootModelFlagOnAFreshInstallOpensOnboarding(t *testing.T) {
	isolateCLIUserState(t)
	var stdout, stderr bytes.Buffer
	var launched tui.Options
	exitCode := runWithDeps([]string{"-m", rootFlagModel}, &stdout, &stderr, appDeps{
		getwd: func() (string, error) { return t.TempDir(), nil },
		newProvider: func(config.ProviderProfile) (qgruntime.Provider, error) {
			t.Fatal("newProvider must not run before the first-run setup completes")
			return nil, nil
		},
		runTUI: func(_ context.Context, options tui.Options) int {
			launched = options
			return exitSuccess
		},
	})
	if exitCode != exitSuccess {
		t.Fatalf("exit = %d, want 0 (onboarding launch), stderr=%q", exitCode, stderr.String())
	}
	if !launched.Setup.Visible || !launched.Setup.Required {
		t.Fatalf("Setup = {Visible:%v Required:%v}, want both true", launched.Setup.Visible, launched.Setup.Required)
	}
	if launched.ModelName != "" || launched.ResumeKeepsFlagModel {
		t.Fatalf("the ignored flag still reached the TUI: ModelName = %q ResumeKeepsFlagModel = %v", launched.ModelName, launched.ResumeKeepsFlagModel)
	}
	if !strings.Contains(stderr.String(), "--model ignorado") {
		t.Fatalf("stderr does not say the flag was ignored: %q", stderr.String())
	}
}

func TestRootModelFlagRefusesANonConversationModel(t *testing.T) {
	isolateCLIUserState(t)
	var stderr bytes.Buffer
	launched := false
	exitCode := runWithDeps([]string{"-m", "jev-1.13"}, &bytes.Buffer{}, &stderr, appDeps{
		getwd: func() (string, error) { return t.TempDir(), nil },
		resolveConfig: func(string, config.Overrides) (config.ResolvedConfig, error) {
			return usableResolvedConfig(3), nil
		},
		runTUI: func(context.Context, tui.Options) int { launched = true; return exitSuccess },
	})
	if exitCode == exitSuccess || launched {
		t.Fatalf("exit = %d launched = %v: a non-conversation model opened the TUI", exitCode, launched)
	}
	if !strings.Contains(stderr.String(), "jev-1.13 não é um modelo de conversa (tipo decisão)") {
		t.Fatalf("stderr does not refuse the model: %s", stderr.String())
	}
}

func TestRootModelFlagStillShowsHelp(t *testing.T) {
	for _, args := range [][]string{
		{"-m", rootFlagModel, "--help"},
		{"-m", rootFlagModel, "-h"},
		{"-m", rootFlagModel, "help"},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			if exitCode := runWithDeps(args, &stdout, &stderr, appDeps{}); exitCode != exitSuccess {
				t.Fatalf("exit = %d stderr=%s", exitCode, stderr.String())
			}
			if !strings.Contains(stdout.String(), "-m, --model") {
				t.Fatalf("help does not mention --model: %s", stdout.String())
			}
		})
	}
}
