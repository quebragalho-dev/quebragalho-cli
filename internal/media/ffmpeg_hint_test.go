package media

import (
	"runtime"
	"strings"
	"testing"
)

func TestFFmpegMissingHintPerPlatform(t *testing.T) {
	cases := []struct {
		name        string
		goos        string
		goarch      string
		want        string
		notExpected []string
	}{
		{
			name: "macOS instala pelo Homebrew",
			goos: "darwin", goarch: "arm64",
			want:        "Instale com: brew install ffmpeg",
			notExpected: []string{"qg ffmpeg baixar", "apt install", "winget"},
		},
		{
			name: "Linux baixa ou usa o apt",
			goos: "linux", goarch: "amd64",
			want:        "Baixe com: qg ffmpeg baixar (download único, ~115–135 MB) ou instale com: sudo apt install ffmpeg",
			notExpected: []string{"brew", "winget"},
		},
		{
			name: "Windows baixa ou usa o winget",
			goos: "windows", goarch: "amd64",
			want:        "Baixe com: qg ffmpeg baixar (download único, ~115–170 MB) ou instale com: winget install Gyan.FFmpeg",
			notExpected: []string{"brew", "apt install"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			hint := FFmpegMissingHint(tc.goos, tc.goarch)
			if hint != tc.want {
				t.Fatalf("aviso = %q, want %q", hint, tc.want)
			}
			for _, unexpected := range tc.notExpected {
				if strings.Contains(hint, unexpected) {
					t.Fatalf("aviso = %q, não deveria citar %q", hint, unexpected)
				}
			}
		})
	}
}

func TestFFmpegMissingHintOffersDownloadOnlyWithPinnedAsset(t *testing.T) {
	for _, goos := range []string{"linux", "windows", "darwin"} {
		for _, goarch := range []string{"amd64", "arm64"} {
			_, pinned := FFmpegAssetFor(goos, goarch)
			hint := FFmpegMissingHint(goos, goarch)
			offers := strings.Contains(hint, "qg ffmpeg baixar")
			if offers != pinned {
				t.Fatalf("%s/%s: aviso oferece download = %v, want %v (%q)", goos, goarch, offers, pinned, hint)
			}
		}
	}
}

func TestFFmpegMissingHintForHostIsNonEmpty(t *testing.T) {
	if hint := FFmpegMissingHint(runtime.GOOS, runtime.GOARCH); hint == "" {
		t.Fatal("aviso vazio para a plataforma do host")
	}
}
