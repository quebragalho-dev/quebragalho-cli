package tools

type EffectClass int

const (
	EffectUnknown EffectClass = iota
	EffectReadOnly
	EffectProcessRead
	EffectWorkspaceWrite
	EffectExternalWrite
	EffectInteractive
)

func (e EffectClass) String() string {
	switch e {
	case EffectUnknown:
		return "unknown"
	case EffectReadOnly:
		return "read_only"
	case EffectProcessRead:
		return "process_read"
	case EffectWorkspaceWrite:
		return "workspace_write"
	case EffectExternalWrite:
		return "external_write"
	case EffectInteractive:
		return "interactive"
	default:
		return "invalid"
	}
}

func (e EffectClass) Valid() bool {
	return e >= EffectUnknown && e <= EffectInteractive
}

type ToolCapabilities struct {
	Effect       EffectClass
	ThreadSafe   bool
	ResourceKeys func(args map[string]any) []string
}

type CapabilityProvider interface {
	Capabilities() ToolCapabilities
}

func UnknownCapabilities() ToolCapabilities {
	return ToolCapabilities{
		Effect:     EffectUnknown,
		ThreadSafe: false,
	}
}

func normalizeCapabilities(caps ToolCapabilities) ToolCapabilities {
	if !caps.Effect.Valid() || caps.Effect != EffectReadOnly {
		caps.ThreadSafe = false
	}
	return caps
}

func CapabilitiesOf(tool Tool) ToolCapabilities {
	if tool == nil {
		return UnknownCapabilities()
	}
	if provider, ok := tool.(CapabilityProvider); ok {
		return normalizeCapabilities(provider.Capabilities())
	}
	return UnknownCapabilities()
}

func (tool baseTool) Capabilities() ToolCapabilities {
	return normalizeCapabilities(tool.capabilities)
}

func (registry *Registry) Capabilities(name string) ToolCapabilities {
	if registry == nil {
		return UnknownCapabilities()
	}
	tool, ok := registry.Get(name)
	if !ok {
		return UnknownCapabilities()
	}
	return CapabilitiesOf(tool)
}
