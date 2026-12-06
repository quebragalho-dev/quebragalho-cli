package trace

import "context"

type ctxKey struct{}

func WithContext(ctx context.Context, r *Recorder) context.Context {
	return context.WithValue(ctx, ctxKey{}, r)
}

func FromContext(ctx context.Context) *Recorder {
	if ctx == nil {
		return nil
	}
	v, _ := ctx.Value(ctxKey{}).(*Recorder)
	return v
}
