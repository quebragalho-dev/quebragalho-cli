package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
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
	if overrides.ActiveProviderModel != "" {
		resolved.Provider.Model = overrides.ActiveProviderModel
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

func TestRootModelFlagResolvesTheConfigOnce(t *testing.T) {
	for _, testCase := range []struct {
		name      string
		args      []string
		fresh     bool
		wantModel string
	}{
		{"with the flag", []string{"-m", rootFlagModel}, false, rootFlagModel},
		{"fresh install", []string{"-m", rootFlagModel}, true, ""},
		{"without the flag", nil, false, "muse-spark-1.3-contributor"},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			isolateCLIUserState(t)
			resolves := 0
			var launched tui.Options
			exitCode := runWithDeps(testCase.args, &bytes.Buffer{}, &bytes.Buffer{}, appDeps{
				getwd: func() (string, error) { return t.TempDir(), nil },
				resolveConfig: func(_ string, overrides config.Overrides) (config.ResolvedConfig, error) {
					resolves++
					if testCase.fresh {
						return config.ResolvedConfig{}, nil
					}
					return configHonoringModelOverride(overrides), nil
				},
				runTUI: func(_ context.Context, options tui.Options) int {
					launched = options
					return exitSuccess
				},
			})
			if exitCode != exitSuccess || resolves != 1 {
				t.Fatalf("exit = %d resolves = %d, want 0 and the config resolved once", exitCode, resolves)
			}
			if launched.ModelName != testCase.wantModel {
				t.Fatalf("ModelName = %q, want %q", launched.ModelName, testCase.wantModel)
			}
		})
	}
}

func TestRootModelFlagRunsTheProviderCommandOnce(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the provider command script is POSIX-shell based")
	}
	isolateCLIUserState(t)
	runs := filepath.Join(t.TempDir(), "runs")
	script := filepath.Join(t.TempDir(), "provider.sh")
	body := `#!/bin/sh
echo run >> "$QG_TEST_RUNS"
if [ "$(wc -l < "$QG_TEST_RUNS" | tr -d ' ')" -gt 1 ]; then echo 'second run refused' >&2; exit 1; fi
printf '%s' '{"activeProvider":"cmd","providers":[{"name":"cmd","provider":"openai-compatible","baseURL":"https://cmd.example/v1","apiKey":"sk-command","model":"gpt-command"}]}'
`
	if err := os.WriteFile(script, []byte(body), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("QG_TEST_RUNS", runs)
	t.Setenv("QG_PROVIDER_COMMAND", script)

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
		t.Fatalf("exit = %d, stderr = %s", exitCode, stderr.String())
	}
	log, err := os.ReadFile(runs)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Count(string(log), "run\n"); got != 1 {
		t.Fatalf("the provider command ran %d times, want 1", got)
	}
	if launched.ModelName != rootFlagModel || launched.ProviderName != "cmd" {
		t.Fatalf("launched on %q at %q, want the flag model %q on the provider command's profile", launched.ModelName, launched.ProviderName, rootFlagModel)
	}
}

func TestRootModelFlagIsReportedWhenTheCredentialFallbackSwitchesProvider(t *testing.T) {
	isolateCLIUserState(t)
	cwd := t.TempDir()
	store := resumeTestStore(t, cwd)
	var stderr bytes.Buffer
	var launched tui.Options
	exitCode := runWithDeps([]string{"-m", rootFlagModel, "--continue", "sess_ok_1"}, &bytes.Buffer{}, &stderr, appDeps{
		getwd: func() (string, error) { return cwd, nil },
		resolveConfig: func(_ string, overrides config.Overrides) (config.ResolvedConfig, error) {
			withoutCredential := config.ProviderProfile{Name: "openai", ProviderKind: config.ProviderKindOpenAI, APIKeyEnv: "QG_TEST_MISSING_KEY", Model: overrides.ActiveProviderModel}
			fallback := config.ProviderProfile{Name: "qg", APIKey: "fixture", Model: "configured-default"}
			return config.ResolvedConfig{Provider: withoutCredential, ActiveProvider: withoutCredential.Name, Providers: []config.ProviderProfile{withoutCredential, fallback}}, nil
		},
		newSessionStore: func() *sessions.Store { return store },
		newProvider:     func(config.ProviderProfile) (qgruntime.Provider, error) { return cliFakeProvider{}, nil },
		runTUI: func(_ context.Context, options tui.Options) int {
			launched = options
			return exitSuccess
		},
	})
	if exitCode != exitSuccess {
		t.Fatalf("exit = %d, stderr = %s", exitCode, stderr.String())
	}
	if launched.ProviderName != "qg" {
		t.Fatalf("ProviderName = %q, want the qg credential fallback", launched.ProviderName)
	}
	if !strings.Contains(stderr.String(), "--model ignorado") {
		t.Fatalf("stderr = %q: the fallback dropped -m without telling the operator", stderr.String())
	}
	if launched.ResumeKeepsFlagModel {
		t.Fatal("ResumeKeepsFlagModel = true: the resume would keep a model the operator never got")
	}
}

func TestRootModelFlagIsReportedWhenSetupOpensOnboarding(t *testing.T) {
	isolateCLIUserState(t)
	cwd := t.TempDir()
	store := resumeTestStore(t, cwd)
	var stderr bytes.Buffer
	var launched tui.Options
	exitCode := runWithDeps([]string{"-m", rootFlagModel, "--continue", "sess_ok_1"}, &bytes.Buffer{}, &stderr, appDeps{
		getwd: func() (string, error) { return cwd, nil },
		resolveConfig: func(_ string, overrides config.Overrides) (config.ResolvedConfig, error) {
			withoutCredential := config.ProviderProfile{Name: "openai", ProviderKind: config.ProviderKindOpenAI, APIKeyEnv: "QG_TEST_MISSING_KEY", Model: overrides.ActiveProviderModel}
			return config.ResolvedConfig{Provider: withoutCredential, ActiveProvider: withoutCredential.Name, Providers: []config.ProviderProfile{withoutCredential}}, nil
		},
		newSessionStore: func() *sessions.Store { return store },
		newProvider:     func(config.ProviderProfile) (qgruntime.Provider, error) { return cliFakeProvider{}, nil },
		runTUI: func(_ context.Context, options tui.Options) int {
			launched = options
			return exitSuccess
		},
	})
	if exitCode != exitSuccess {
		t.Fatalf("exit = %d, stderr = %s", exitCode, stderr.String())
	}
	if !launched.Setup.Required {
		t.Fatal("Setup.Required = false, want the onboarding wizard")
	}
	if !strings.Contains(stderr.String(), "--model ignorado") {
		t.Fatalf("stderr = %q: onboarding dropped -m without telling the operator", stderr.String())
	}
	if launched.ResumeKeepsFlagModel {
		t.Fatal("ResumeKeepsFlagModel = true: the resume would claim a model the wizard replaced")
	}
}
