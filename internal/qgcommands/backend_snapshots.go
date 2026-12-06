package qgcommands

import (
	"net/url"
	"sort"
	"strings"

	"github.com/quebragalho-dev/quebragalho-cli/internal/hooks"
	"github.com/quebragalho-dev/quebragalho-cli/internal/mcp"
	"github.com/quebragalho-dev/quebragalho-cli/internal/plugins"
	"github.com/quebragalho-dev/quebragalho-cli/internal/redaction"
)

type MCPServerSnapshot struct {
	Name         string `json:"name"`
	Type         string `json:"type"`
	Identity     string `json:"identity,omitempty"`
	URL          string `json:"url,omitempty"`
	Command      string `json:"command,omitempty"`
	ArgCount     int    `json:"argCount"`
	EnvKeyCount  int    `json:"envKeyCount"`
	HeaderCount  int    `json:"headerCount"`
	ToolCount    int    `json:"toolCount"`
	AllowGranted int    `json:"allowGranted"`
	DenyGranted  int    `json:"denyGranted"`
}

type HookSnapshot struct {
	ID      string   `json:"id"`
	Name    string   `json:"name,omitempty"`
	Event   string   `json:"event"`
	Matcher string   `json:"matcher,omitempty"`
	Command string   `json:"command"`
	Args    []string `json:"args,omitempty"`
	Enabled bool     `json:"enabled"`
	Source  string   `json:"source,omitempty"`
}

type PluginSnapshot struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	Version      string `json:"version,omitempty"`
	Description  string `json:"description,omitempty"`
	Enabled      bool   `json:"enabled"`
	Source       string `json:"source"`
	Root         string `json:"root,omitempty"`
	PluginDir    string `json:"pluginDir,omitempty"`
	ManifestPath string `json:"manifestPath,omitempty"`
	ToolCount    int    `json:"toolCount"`
	PromptCount  int    `json:"promptCount"`
	SkillCount   int    `json:"skillCount"`
	HookCount    int    `json:"hookCount"`
}

type BackendLifecycleSnapshot struct {
	MCPServers []MCPServerSnapshot `json:"mcpServers"`
	Hooks      []HookSnapshot      `json:"hooks"`
	Plugins    []PluginSnapshot    `json:"plugins"`
}

func MCPServerSnapshotFromServer(server mcp.Server) MCPServerSnapshot {
	return MCPServerSnapshot{
		Name:        strings.TrimSpace(server.Name),
		Type:        string(server.Type),
		URL:         stripURLCredentialsFromURL(server.URL),
		Command:     redactSnapshotString(server.Command),
		ArgCount:    len(server.Args),
		EnvKeyCount: len(server.Env),
		HeaderCount: len(server.Headers),
	}
}

func MCPServerSnapshots(servers []mcp.Server) []MCPServerSnapshot {
	snapshots := make([]MCPServerSnapshot, 0, len(servers))
	for _, server := range servers {
		snapshots = append(snapshots, MCPServerSnapshotFromServer(server))
	}
	sort.SliceStable(snapshots, func(left, right int) bool {
		return snapshots[left].Name < snapshots[right].Name
	})
	return snapshots
}

type MCPServerCounts struct {
	ToolCount    int
	AllowGranted int
	DenyGranted  int
}

func HookSnapshotFromDefinition(def hooks.Definition, source hooks.ConfigSource) HookSnapshot {
	return HookSnapshot{
		ID:      redactSnapshotString(def.ID),
		Name:    redactSnapshotString(def.Name),
		Event:   string(def.Event),
		Matcher: redactSnapshotString(def.Matcher),
		Command: redactSnapshotString(def.Command),
		Args:    redactStringSlice(def.Args),
		Enabled: def.Enabled,
		Source:  string(source),
	}
}

func HookSnapshots(definitions []hooks.Definition) []HookSnapshot {
	return hookSnapshotsWithSource(definitions, "")
}

func hookSnapshotsWithSource(definitions []hooks.Definition, source hooks.ConfigSource) []HookSnapshot {
	snapshots := make([]HookSnapshot, 0, len(definitions))
	for _, def := range definitions {
		snapshots = append(snapshots, HookSnapshotFromDefinition(def, source))
	}
	sort.SliceStable(snapshots, func(left, right int) bool {
		if snapshots[left].ID != snapshots[right].ID {
			return snapshots[left].ID < snapshots[right].ID
		}
		return snapshots[left].Event < snapshots[right].Event
	})
	return snapshots
}

func PluginSnapshotFromPlugin(plugin plugins.LoadedPlugin) PluginSnapshot {
	return PluginSnapshot{
		ID:           redactSnapshotString(plugin.ID),
		Name:         redactSnapshotString(plugin.Name),
		Version:      redactSnapshotString(plugin.Version),
		Description:  redactSnapshotString(plugin.Description),
		Enabled:      plugin.Enabled,
		Source:       string(plugin.Source),
		Root:         redactSnapshotString(plugin.Root),
		PluginDir:    redactSnapshotString(plugin.PluginDir),
		ManifestPath: redactSnapshotString(plugin.ManifestPath),
		ToolCount:    len(plugin.Tools),
		PromptCount:  len(plugin.Prompts),
		SkillCount:   len(plugin.Skills),
		HookCount:    len(plugin.Hooks),
	}
}

func PluginSnapshots(loaded []plugins.LoadedPlugin) []PluginSnapshot {
	snapshots := make([]PluginSnapshot, 0, len(loaded))
	for _, plugin := range loaded {
		snapshots = append(snapshots, PluginSnapshotFromPlugin(plugin))
	}
	sort.SliceStable(snapshots, func(left, right int) bool {
		return snapshots[left].ID < snapshots[right].ID
	})
	return snapshots
}

func NewBackendLifecycleSnapshot(servers []mcp.Server, hookDefs []hooks.Definition, loaded []plugins.LoadedPlugin) BackendLifecycleSnapshot {
	return BackendLifecycleSnapshot{
		MCPServers: MCPServerSnapshots(servers),
		Hooks:      HookSnapshots(hookDefs),
		Plugins:    PluginSnapshots(loaded),
	}
}

func redactStringSlice(values []string) []string {
	if len(values) == 0 {
		return nil
	}
	out := make([]string, len(values))
	for index, value := range values {
		trimmed := strings.TrimSpace(value)
		if trimmed == "" {
			out[index] = ""
			continue
		}
		out[index] = redactSnapshotString(trimmed)
	}
	return out
}

func redactSnapshotString(value string) string {
	return redaction.RedactString(strings.TrimSpace(value), redaction.Options{})
}

func stripURLCredentialsFromURL(value string) string {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return ""
	}
	parsed, err := url.Parse(trimmed)
	if err != nil || parsed == nil {
		return redactSnapshotString(trimmed)
	}
	if parsed.Scheme == "" && parsed.Host == "" {
		return redactSnapshotString(trimmed)
	}
	if parsed.User == nil {
		return redactSensitiveURLQuery(parsed, trimmed)
	}
	parsed.User = nil
	return redactSensitiveURLQuery(parsed, trimmed)
}

func redactSensitiveURLQuery(parsed *url.URL, fallback string) string {
	if parsed.RawQuery != "" {
		parsed.RawQuery = redactSensitiveRawQuery(parsed.RawQuery)
	}
	if parsed.Fragment != "" {
		parsed.Fragment = redactSensitiveRawQuery(parsed.Fragment)
	}
	out := parsed.String()
	if strings.TrimSpace(out) == "" {
		return fallback
	}
	return out
}

func redactSensitiveRawQuery(rawQuery string) string {
	parts := strings.Split(rawQuery, "&")
	for index, part := range parts {
		if part == "" {
			continue
		}
		key, _, hasValue := strings.Cut(part, "=")
		decodedKey, err := url.QueryUnescape(key)
		if err != nil {
			decodedKey = key
		}
		if !isSensitiveURLKey(decodedKey) || !hasValue {
			continue
		}
		parts[index] = key + "=[REDACTED]"
	}
	return strings.Join(parts, "&")
}

func isSensitiveURLKey(key string) bool {
	key = strings.ToLower(strings.TrimSpace(key))
	key = strings.ReplaceAll(key, "-", "_")
	if key == "key" {
		return true
	}
	for _, token := range []string{"token", "secret", "password", "passwd", "api_key", "apikey", "access_key", "auth", "credential"} {
		if strings.Contains(key, token) {
			return true
		}
	}
	return false
}
