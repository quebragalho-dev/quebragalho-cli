package cli

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/quebragalho-dev/quebragalho-cli/internal/config"
	"github.com/quebragalho-dev/quebragalho-cli/internal/qgruntime"
)

func TestRunExecDropsImagesOnNonVisionModelWithWarning(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "shot.png"), pngBytes, 0o600); err != nil {
		t.Fatal(err)
	}

	exitCode, _, stderr := runExecWithEcho(t, []string{
		"exec", "--cwd", root,
		"--model", "my-custom-vision-less-model",
		"--image", "shot.png",
		"describe the screenshot",
	})

	if exitCode != 0 {
		t.Fatalf("expected exit code 0 (drop+warn, never error), got %d: %s", exitCode, stderr)
	}
	if !strings.Contains(stderr, "does not support image input") {
		t.Fatalf("expected non-vision warning on stderr, got %q", stderr)
	}
}

func TestRunExecRejectsUnsupportedImageType(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "notes.txt"), []byte("not an image at all"), 0o600); err != nil {
		t.Fatal(err)
	}

	exitCode, _, stderr := runExecWithEcho(t, []string{
		"exec", "--cwd", root,
		"--image", "notes.txt",
		"look",
	})

	if exitCode != 2 {
		t.Fatalf("expected usage exit code 2, got %d: %s", exitCode, stderr)
	}
	if !strings.Contains(stderr, "unsupported image type") {
		t.Fatalf("expected unsupported-image-type error on stderr, got %q", stderr)
	}
}

func runExecImageWithModelsAPI(t *testing.T, modelID, modelsPayload string) (int, string, string, *capturingImageProvider, *atomic.Int32) {
	t.Helper()
	isolateCLIUserState(t)
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "shot.png"), pngBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	var modelsRequests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" {
			http.NotFound(w, r)
			return
		}
		modelsRequests.Add(1)
		_, _ = w.Write([]byte(modelsPayload))
	}))
	defer server.Close()
	provider := &capturingImageProvider{}
	var stdout bytes.Buffer
	var stderr bytes.Buffer

	exitCode := runWithDeps([]string{
		"exec", "--cwd", root,
		"--model", modelID,
		"--image", "shot.png",
		"describe the screenshot",
	}, &stdout, &stderr, appDeps{
		getwd: func() (string, error) { return root, nil },
		resolveConfig: func(_ string, _ config.Overrides) (config.ResolvedConfig, error) {
			return config.ResolvedConfig{
				ActiveProvider: "qg",
				Provider: config.ProviderProfile{
					Name:         "qg",
					CatalogID:    "qg",
					ProviderKind: config.ProviderKindOpenAICompatible,
					BaseURL:      server.URL + "/v1",
					APIKey:       "sk-test",
					Model:        modelID,
				},
				MaxTurns: 1,
			}, nil
		},
		newProvider: func(config.ProviderProfile) (qgruntime.Provider, error) {
			return provider, nil
		},
		selectSandboxBackend: availableSandboxBackendStub,
	})
	return exitCode, stdout.String(), stderr.String(), provider, &modelsRequests
}

func TestRunExecAPIVisionCapabilityAllowsImage(t *testing.T) {
	exitCode, _, stderr, provider, modelsRequests := runExecImageWithModelsAPI(t, "minimax-m4", `{"data":[{"id":"minimax-m4","capabilities":{"tools":true,"vision":true,"reasoning":true},"input_modalities":null}]}`)

	if exitCode != 0 {
		t.Fatalf("expected exit code 0, got %d: %s", exitCode, stderr)
	}
	if strings.Contains(stderr, "does not support image input") {
		t.Fatalf("API vision=true model must not drop the image: %q", stderr)
	}
	provider.mu.Lock()
	defer provider.mu.Unlock()
	if len(provider.images) != 1 {
		t.Fatalf("expected image to reach provider, got %d", len(provider.images))
	}
	if got := modelsRequests.Load(); got != 1 {
		t.Fatalf("/models requests = %d, want 1", got)
	}
}

func TestRunExecRegistryVisionModelDoesNotCallModelsAPI(t *testing.T) {
	exitCode, _, stderr, provider, modelsRequests := runExecImageWithModelsAPI(t, "muse-spark-1.3-contributor", `{"data":[]}`)

	if exitCode != 0 {
		t.Fatalf("expected exit code 0, got %d: %s", exitCode, stderr)
	}
	provider.mu.Lock()
	defer provider.mu.Unlock()
	if len(provider.images) != 1 {
		t.Fatalf("expected image to reach provider, got %d", len(provider.images))
	}
	if got := modelsRequests.Load(); got != 0 {
		t.Fatalf("/models requests = %d, want 0", got)
	}
}

func TestRunExecAPIVisionFalseDropsImage(t *testing.T) {
	exitCode, _, stderr, provider, _ := runExecImageWithModelsAPI(t, "gpt-5-api-text", `{"data":[{"id":"gpt-5-api-text","capabilities":{"tools":true,"vision":false,"reasoning":true},"input_modalities":null}]}`)

	if exitCode != 0 {
		t.Fatalf("expected exit code 0, got %d: %s", exitCode, stderr)
	}
	if !strings.Contains(stderr, "does not support image input") {
		t.Fatalf("API vision=false model must drop the image with a warning: %q", stderr)
	}
	provider.mu.Lock()
	defer provider.mu.Unlock()
	if len(provider.images) != 0 {
		t.Fatalf("vision=false image reached provider: %d", len(provider.images))
	}
}
