package qggit

import (
	"context"
	"strings"
)

func HasUpstream(ctx context.Context, cwd, branch string, runGit Runner) (bool, error) {
	branch = strings.TrimSpace(branch)
	if branch == "" {
		return false, nil
	}
	ref := UpstreamRef(ctx, cwd, branch, runGit)
	if ref == "" {
		return false, nil
	}
	suffix := "/" + branch
	if strings.HasSuffix(ref, suffix) && len(ref) > len(suffix) {
		return true, nil
	}
	return false, nil
}
