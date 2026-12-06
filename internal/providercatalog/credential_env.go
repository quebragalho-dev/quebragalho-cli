package providercatalog

import "strings"

var qgCredentialEnvVars = []string{"QG_API_KEY", "QUEBRAGALHO_API_KEY"}

var notifySecretEnvVars = []string{"QG_NOTIFY_WEBHOOK_URL"}

func QGCredentialEnvVars() []string {
	return append([]string(nil), qgCredentialEnvVars...)
}

func WithoutQGCredentials(env []string) []string {
	out := make([]string, 0, len(env))
	for _, kv := range env {
		key, _, _ := strings.Cut(kv, "=")
		if isQGCredentialEnvVar(key) || isNotifySecretEnvVar(key) {
			continue
		}
		out = append(out, kv)
	}
	return out
}

func isQGCredentialEnvVar(key string) bool {
	for _, name := range qgCredentialEnvVars {
		if strings.EqualFold(strings.TrimSpace(key), name) {
			return true
		}
	}
	return false
}

func isNotifySecretEnvVar(key string) bool {
	for _, name := range notifySecretEnvVars {
		if strings.EqualFold(strings.TrimSpace(key), name) {
			return true
		}
	}
	return false
}
