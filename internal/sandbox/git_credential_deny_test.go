package sandbox

import (
	"os"
	"path/filepath"
	"testing"
)

// See #816.

// See #815.
func TestCredentialDenyReadPathsCoversGitCredentialStores(t *testing.T) {
	home := t.TempDir()
	configHome := filepath.Join(home, ".config")
	if err := os.MkdirAll(filepath.Join(configHome, "git"), 0o700); err != nil {
		t.Fatal(err)
	}
	gitCredentials := filepath.Join(home, ".git-credentials")
	xdgCredentials := filepath.Join(configHome, "git", "credentials")
	gitConfig := filepath.Join(configHome, "git", "config")
	for _, path := range []string{gitCredentials, xdgCredentials, gitConfig} {
		if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	denied := credentialDenyReadPathsIn(credentialPathOptions{
		Homes:      []string{home},
		ConfigDirs: []string{configHome},
	}, nil).Paths
	covered := func(target string) bool {
		norm := normalizeProfilePath(target)
		for _, entry := range denied {
			if entry == norm || pathWithinRoot(entry, norm) {
				return true
			}
		}
		return false
	}

	if !covered(gitCredentials) {
		t.Fatalf("~/.git-credentials is readable; deny list = %v", denied)
	}
	if !covered(xdgCredentials) {
		t.Fatalf("~/.config/git/credentials is readable; deny list = %v", denied)
	}
	if covered(gitConfig) {
		t.Fatalf("~/.config/git/config was denied; a sandboxed git loses its identity config")
	}
}

func TestGitCredentialDenyYieldsToExplicitAllowRead(t *testing.T) {
	home := t.TempDir()
	gitCredentials := filepath.Join(home, ".git-credentials")
	if err := os.WriteFile(gitCredentials, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	target := normalizeProfilePath(gitCredentials)
	listed := func(entries []string) bool {
		for _, entry := range entries {
			if entry == target {
				return true
			}
		}
		return false
	}

	if !listed(credentialDenyReadPathsIn(credentialPathOptions{Homes: []string{home}}, nil).Paths) {
		t.Fatalf("~/.git-credentials is not denied without an allowRead; nothing for the grant to override")
	}
	if listed(credentialDenyReadPathsIn(credentialPathOptions{Homes: []string{home}}, []string{home}).Paths) {
		t.Fatalf("explicit allowRead %q did not re-include the credential store", home)
	}
}
