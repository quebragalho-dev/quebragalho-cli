package tools

import (
	"context"
	"strings"
	"unicode/utf8"
)

type ExplicitModelTool interface {
	Tool
	ExplicitModelArg() string
}

const (
	MediaKindImage = "image"
	MediaKindVideo = "video"
)

func joinNoRetry(message string) string {
	const instruction = "Do not retry this generation without asking the user first."
	trimmed := strings.TrimRight(message, " \t\r\n")
	if r, _ := utf8.DecodeLastRuneInString(trimmed); r != utf8.RuneError && strings.ContainsRune(".!?:;…", r) {
		return trimmed + " " + instruction
	}
	return trimmed + ". " + instruction
}

type MediaKindTool interface {
	Tool
	MediaKind() string
}

type BalanceSpendingTool interface {
	ExplicitModelTool
	SpendingApprovalReason(ctx context.Context, args map[string]any) (string, error)
}

func IsBalanceSpendingTool(tool Tool) bool {
	_, ok := tool.(BalanceSpendingTool)
	return ok
}
