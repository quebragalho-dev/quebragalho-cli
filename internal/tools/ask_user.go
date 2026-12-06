package tools

import (
	"context"
	"fmt"
	"strings"
)

type AskUserQuestion struct {
	Question           string
	Header             string
	Options            []string
	OptionDescriptions []string
	Recommended        string
	MultiSelect        bool
}

const askUserNonInteractiveMessage = "No interactive user is available to answer questions. " +
	"Proceed with your best assumption, explicitly stating the assumptions you are making."

type askUserTool struct {
	baseTool
}

func NewAskUserTool() *askUserTool {
	return &askUserTool{
		baseTool: baseTool{
			name: "ask_user",
			description: "Ask the user one or more clarifying questions and wait for their answers. " +
				"Use ONLY for genuinely blocking ambiguity that you cannot resolve from the workspace or reasonable assumptions. " +
				"When the answer is likely one of a small set, you MAY include 2-4 suggested `options` and mark one as `recommended` " +
				"(it must match one of the options) — an interactive front-end shows these as a quick picker with a \"type my own\" fallback. " +
				"Options are optional: omit them for open-ended questions. " +
				"If no interactive user is available, this returns guidance to proceed with your best assumption instead of blocking.",
			parameters: Schema{
				Type: "object",
				Properties: map[string]PropertySchema{
					"header": {
						Type:        "string",
						Description: "Optional short heading shown above the questions.",
					},
					"questions": {
						Type:        "array",
						Description: "One or more questions to ask the user.",
						MinItems:    intPtr(1),
						Items: &PropertySchema{
							Type: "object",
							Properties: map[string]PropertySchema{
								"question": {Type: "string", Description: "The non-empty question to ask the user.", MinLength: intPtr(1)},
								"header": {
									Type:        "string",
									Description: "Optional short title (2-3 words) used as this question's tab label in a multi-question prompt.",
								},
								"options": {
									Type:        "array",
									Description: "Optional list of 2-4 suggested answer choices (string labels) for a quick picker.",
									Items:       &PropertySchema{Type: "string"},
								},
								"optionDescriptions": {
									Type:        "array",
									Description: "Optional one-line descriptions aligned by index to options.",
									Items:       &PropertySchema{Type: "string"},
								},
								"recommended": {
									Type:        "string",
									Description: "Optional recommended choice; must match one of options. Preselected as the default in the picker.",
								},
								"multiSelect": {
									Type:        "boolean",
									Description: "Whether multiple options may be selected (defaults to false).",
								},
							},
							Required: []string{"question"},
						},
					},
				},
				Required:             []string{"questions"},
				AdditionalProperties: false,
			},
			safety:       readOnlySafety("Asks the user clarifying questions; gathers input only."),
			capabilities: ToolCapabilities{Effect: EffectInteractive, ThreadSafe: false},
		},
	}
}

func (tool *askUserTool) Run(_ context.Context, args map[string]any) Result {
	if _, err := ParseAskUserQuestions(args); err != nil {
		return errorResult("Error: Invalid arguments for ask_user: " + err.Error())
	}
	return okResult(askUserNonInteractiveMessage)
}

func AskUserNonInteractiveMessage() string {
	return askUserNonInteractiveMessage
}

func ParseAskUserQuestions(args map[string]any) ([]AskUserQuestion, error) {
	raw, ok := args["questions"]
	if !ok || raw == nil {
		return nil, fmt.Errorf("questions is required")
	}
	items, ok := raw.([]any)
	if !ok {
		return nil, fmt.Errorf("questions must be an array")
	}
	if len(items) == 0 {
		return nil, fmt.Errorf("questions must contain at least one question")
	}

	questions := make([]AskUserQuestion, 0, len(items))
	for index, item := range items {
		if text, ok := item.(string); ok {
			if strings.TrimSpace(text) == "" {
				return nil, fmt.Errorf("question %d must not be empty", index+1)
			}
			questions = append(questions, AskUserQuestion{Question: text})
			continue
		}
		object, ok := item.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("question %d must be an object or string", index+1)
		}
		text, err := questionTextArg(object)
		if err != nil {
			return nil, fmt.Errorf("question %d %s", index+1, err.Error())
		}
		multiSelect, _ := boolArg(object, "multiSelect", false)
		options, optionDescriptions := coerceAskUserOptions(object["options"], object["optionDescriptions"])
		questions = append(questions, AskUserQuestion{
			Question:           text,
			Header:             firstStringKey(object, "header"),
			Options:            options,
			OptionDescriptions: optionDescriptions,
			Recommended:        recommendedOption(object["recommended"], options),
			MultiSelect:        multiSelect,
		})
	}
	return questions, nil
}

func questionTextArg(object map[string]any) (string, error) {
	for _, key := range []string{"question", "prompt", "text", "q", "title"} {
		if v, ok := object[key]; ok && v != nil {
			if s, ok := v.(string); ok && strings.TrimSpace(s) != "" {
				return s, nil
			}
		}
	}
	return "", fmt.Errorf("question is required")
}

func recommendedOption(value any, options []string) string {
	raw, ok := value.(string)
	if !ok {
		return ""
	}
	raw = strings.TrimSpace(raw)
	if raw == "" || len(options) == 0 {
		return ""
	}
	for _, option := range options {
		if option == raw {
			return option
		}
	}
	for _, option := range options {
		if strings.EqualFold(strings.TrimSpace(option), raw) {
			return option
		}
	}
	return ""
}

func firstStringKey(object map[string]any, keys ...string) string {
	for _, key := range keys {
		if value, ok := object[key]; ok {
			if s, ok := value.(string); ok && strings.TrimSpace(s) != "" {
				return strings.TrimSpace(s)
			}
		}
	}
	return ""
}

func coerceAskUserOptions(optionsValue, descsValue any) (labels []string, descriptions []string) {
	if items, ok := optionsValue.([]any); ok {
		for _, item := range items {
			switch value := item.(type) {
			case string:
				if s := strings.TrimSpace(value); s != "" {
					labels = append(labels, s)
					descriptions = append(descriptions, "")
				}
			case map[string]any:
				label := firstStringKey(value, "label", "value", "text", "name", "title", "option")
				if label == "" {
					continue
				}
				labels = append(labels, label)
				descriptions = append(descriptions, firstStringKey(value, "description", "desc", "detail", "hint", "subtitle"))
			}
		}
	} else {
		labels = coerceStringSlice(optionsValue)
		descriptions = make([]string, len(labels))
	}
	parallel := coerceStringSlice(descsValue)
	for index := range labels {
		if index < len(descriptions) && strings.TrimSpace(descriptions[index]) != "" {
			continue
		}
		if index < len(parallel) {
			for len(descriptions) <= index {
				descriptions = append(descriptions, "")
			}
			descriptions[index] = parallel[index]
		}
	}
	for len(descriptions) < len(labels) {
		descriptions = append(descriptions, "")
	}
	for _, description := range descriptions {
		if strings.TrimSpace(description) != "" {
			return labels, descriptions
		}
	}
	return labels, nil
}

func FormatAskUserAnswers(questions []AskUserQuestion, answers []string) string {
	anyAnswered := false
	for index := range questions {
		if index < len(answers) && strings.TrimSpace(answers[index]) != "" {
			anyAnswered = true
			break
		}
	}

	lines := make([]string, 0, len(questions)*3+2)
	if len(questions) > 0 && !anyAnswered {
		lines = append(lines, "[note] The user dismissed this prompt without answering. Treat this as a skip: do not assume a default — ask again more specifically, or proceed only if the intent is already unambiguous.")
		lines = append(lines, "")
	}
	for index, question := range questions {
		answer := ""
		if index < len(answers) {
			answer = strings.TrimSpace(answers[index])
		}
		if answer == "" {
			if anyAnswered {
				answer = "(left blank)"
			} else {
				answer = "(skipped)"
			}
		}
		lines = append(lines, fmt.Sprintf("%d. [question] %s", index+1, question.Question))
		lines = append(lines, "[answer] "+answer)
		lines = append(lines, "")
	}
	return strings.TrimSpace(strings.Join(lines, "\n"))
}
