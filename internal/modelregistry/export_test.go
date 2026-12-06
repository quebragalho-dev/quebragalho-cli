package modelregistry

func Modes() []Mode {
	modes := make([]Mode, len(defaultModes))
	for index, mode := range defaultModes {
		modes[index] = cloneMode(mode)
	}
	return modes
}
