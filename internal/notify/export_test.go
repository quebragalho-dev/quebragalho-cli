package notify

func Enabled(mode Mode) bool {
	return mode != "" && mode != ModeOff
}
