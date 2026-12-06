package agent

import (
	"context"

	"github.com/quebragalho-dev/quebragalho-cli/internal/qgruntime"
)

type sessionProvider struct {
	session qgruntime.TurnSession
}

func (s sessionProvider) StreamCompletion(ctx context.Context, request qgruntime.CompletionRequest) (<-chan qgruntime.StreamEvent, error) {
	return s.session.Stream(ctx, request)
}
