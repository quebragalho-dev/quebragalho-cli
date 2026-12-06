package streamjson

func ParsePrompt(input string) (string, error) {
	events, err := ParseInput(input)
	if err != nil {
		return "", err
	}
	return ResolvePrompt(events)
}
