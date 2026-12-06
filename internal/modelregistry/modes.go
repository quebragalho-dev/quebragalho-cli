package modelregistry

import "strings"

type Mode struct {
	Name          string
	Description   string
	Model         string
	Effort        ReasoningEffort
	MaxTurns      int
	EnabledTools  []string
	DisabledTools []string
}

var defaultModes = []Mode{
	{
		Name:        "smart",
		Description: "QG default coding model.",
		Model:       "muse-spark-1.3-contributor",
	},
}

func LookupMode(name string) (Mode, bool) {
	normalized := strings.ToLower(strings.TrimSpace(name))
	if normalized == "" {
		return Mode{}, false
	}
	for _, mode := range defaultModes {
		if mode.Name == normalized {
			return cloneMode(mode), true
		}
	}
	return Mode{}, false
}

func ModeNames() []string {
	names := make([]string, len(defaultModes))
	for index, mode := range defaultModes {
		names[index] = mode.Name
	}
	return names
}

func cloneMode(mode Mode) Mode {
	mode.EnabledTools = append([]string{}, mode.EnabledTools...)
	mode.DisabledTools = append([]string{}, mode.DisabledTools...)
	return mode
}
