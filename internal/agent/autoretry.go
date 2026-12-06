package agent

import (
	"context"
	"errors"
	"fmt"
	"math/rand"
	"strings"
	"time"

	"github.com/quebragalho-dev/quebragalho-cli/internal/errhint"
	"github.com/quebragalho-dev/quebragalho-cli/internal/providers/providerio"
	"github.com/quebragalho-dev/quebragalho-cli/internal/qgruntime"
	"github.com/quebragalho-dev/quebragalho-cli/internal/trace"
)

const maxModelCallAttempts = 10

const autoRetryBaseDelay = 7500 * time.Millisecond

const autoRetryMaxDelay = 5 * time.Minute

type RetryWaitInfo struct {
	Attempt         int
	MaxAttempts     int
	Wait            time.Duration
	Summary         string
	DiscardedOutput bool
	Active          bool
}

func isRetryableModelError(ctx context.Context, err error) bool {
	if err == nil || ctx.Err() != nil {
		return false
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	if errors.Is(err, ErrPermissionApprovalCanceled) {
		return false
	}
	msg := strings.ToLower(err.Error())
	if msg == "" {
		return false
	}
	if isContextLimitError(msg) || isImageRejectionError(err) {
		return false
	}
	if strings.Contains(msg, "insufficient") ||
		strings.Contains(msg, "saldo insuficiente") ||
		strings.Contains(msg, "payment required") {
		return false
	}
	var statusErr *providerio.StatusError
	if errors.As(err, &statusErr) {
		if statusErr.StatusCode == 402 {
			return false
		}
		if statusErr.StatusCode != 0 {
			switch statusErr.StatusCode {
			case 408, 425, 429, 500, 502, 503, 504, 529:
				return true
			default:
				return false
			}
		}
	}
	if errhint.HasStatusCode(msg, "400", "401", "402", "403", "404") {
		return false
	}
	for _, needle := range []string{
		"unauthorized",
		"invalid api key",
		"forbidden",
		"model_not_allowed",
		"model not allowed",
		"model not found",
	} {
		if strings.Contains(msg, needle) {
			return false
		}
	}
	if errhint.HasStatusCode(msg, "408", "425", "429", "500", "502", "503", "504", "529") {
		return true
	}
	if isStreamTimeoutError(msg) {
		return true
	}
	for _, needle := range []string{
		"rate limit",
		"too many requests",
		"slow down",
		"overloaded",
		"service unavailable",
		"bad gateway",
		"gateway timeout",
		"internal server error",
		"upstream",
		"proxy",
		"eof",
		"connection reset",
		"connection refused",
		"connection aborted",
		"connection closed",
		"broken pipe",
		"timeout",
		"timed out",
		"temporarily unavailable",
		"server closed",
		"unexpected end",
		"network",
		"no such host",
		"name resolution",
		"dns",
		"tls handshake",
	} {
		if strings.Contains(msg, needle) {
			return true
		}
	}
	return false
}

func autoRetryDelay(retry int, retryAfter time.Duration) time.Duration {
	if retryAfter > 0 {
		if retryAfter > autoRetryMaxDelay {
			return autoRetryMaxDelay
		}
		return retryAfter
	}
	wait := autoRetryBaseDelay
	for i := 1; i < retry; i++ {
		if wait >= autoRetryMaxDelay {
			return autoRetryMaxDelay
		}
		wait *= 2
	}
	if wait > autoRetryMaxDelay {
		return autoRetryMaxDelay
	}
	return wait
}

func autoRetryJitter(d time.Duration) time.Duration {
	if d <= 0 {
		return d
	}
	tenth := d / 10
	return d - tenth + time.Duration(rand.Int63n(int64(tenth)*2+1))
}

func parseRetryAfterHint(msg string) time.Duration {
	lowered := strings.ToLower(msg)
	for _, marker := range []string{"retry-after:", "retry-after", "retry after", "retry in"} {
		rest := lowered
		for {
			idx := strings.Index(rest, marker)
			if idx < 0 {
				break
			}
			rest = rest[idx+len(marker):]
			digits := ""
			for _, r := range strings.TrimLeft(rest, " :") {
				if r >= '0' && r <= '9' {
					digits += string(r)
					continue
				}
				break
			}
			if digits == "" {
				continue
			}
			var seconds int64
			for _, r := range digits {
				seconds = seconds*10 + int64(r-'0')
				if seconds > int64(autoRetryMaxDelay/time.Second) {
					return autoRetryMaxDelay
				}
			}
			if seconds > 0 {
				return time.Duration(seconds) * time.Second
			}
		}
	}
	return 0
}

func shortRetrySummary(msg string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(msg), "\n")
	line = strings.Join(strings.Fields(line), " ")
	const maxSummaryRunes = 120
	if runes := []rune(line); len(runes) > maxSummaryRunes {
		return string(runes[:maxSummaryRunes]) + "…"
	}
	return line
}

func formatRetryWait(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	if d < time.Minute {
		return fmt.Sprintf("%ds", int(d.Seconds()))
	}
	return fmt.Sprintf("%dm %02ds", int(d/time.Minute), int(d.Seconds())%60)
}

type retryPhase int

const (
	retryIdle retryPhase = iota
	retryWaiting
	retryExhausted
)

func (p retryPhase) String() string {
	switch p {
	case retryIdle:
		return "idle"
	case retryWaiting:
		return "waiting"
	case retryExhausted:
		return "exhausted"
	default:
		return "unknown"
	}
}

type retryEvent int

const (
	retryEvSchedule retryEvent = iota
	retryEvSucceed
	retryEvNonRetryable
	retryEvExhausted
	retryEvCancel
	retryEvSleepAbort
)

func (e retryEvent) String() string {
	switch e {
	case retryEvSchedule:
		return "schedule"
	case retryEvSucceed:
		return "succeed"
	case retryEvNonRetryable:
		return "nonRetryable"
	case retryEvExhausted:
		return "exhausted"
	case retryEvCancel:
		return "cancel"
	case retryEvSleepAbort:
		return "sleepAbort"
	default:
		return "unknown"
	}
}

var retryTransitions = map[retryPhase]map[retryEvent]retryPhase{
	retryIdle: {
		retryEvSchedule:     retryWaiting,
		retryEvSucceed:      retryIdle,
		retryEvNonRetryable: retryIdle,
		retryEvExhausted:    retryExhausted,
		retryEvCancel:       retryIdle,
	},
	retryWaiting: {
		retryEvSchedule:     retryWaiting,
		retryEvSucceed:      retryIdle,
		retryEvNonRetryable: retryIdle,
		retryEvExhausted:    retryExhausted,
		retryEvCancel:       retryIdle,
		retryEvSleepAbort:   retryIdle,
	},
	retryExhausted: {},
}

func (r *modelCallRetrier) transition(ev retryEvent) (ok bool) {
	next, legal := retryTransitions[r.phase][ev]
	if !legal {
		return false
	}
	leavingWaiting := r.phase == retryWaiting && next != retryWaiting
	r.phase = next
	if leavingWaiting && r.onWait != nil {
		r.onWait(RetryWaitInfo{Active: false})
	}
	return true
}

type modelCallRetrier struct {
	used   int
	phase  retryPhase
	sleep  func(context.Context, time.Duration) error
	jitter func(time.Duration) time.Duration
	notify func(attempt, max int, wait time.Duration, errMsg string, discarded bool)
	onWait func(RetryWaitInfo)
}

func newModelCallRetrier(options Options) *modelCallRetrier {
	retrier := &modelCallRetrier{
		sleep:  sleepWithContext,
		jitter: autoRetryJitter,
		onWait: options.OnRetryWait,
	}
	if options.RetrySleep != nil {
		retrier.sleep = options.RetrySleep
	}
	if options.OnReasoning != nil {
		onReasoning := options.OnReasoning
		retrier.notify = func(attempt, max int, wait time.Duration, errMsg string, discarded bool) {
			notice := fmt.Sprintf("\n[%s · tentando novamente em %s… %d/%d]\n",
				shortRetrySummary(errMsg), formatRetryWait(wait), attempt, max)
			if discarded {
				notice = fmt.Sprintf("\n[%s · saída parcial descartada — tentando novamente em %s… %d/%d]\n",
					shortRetrySummary(errMsg), formatRetryWait(wait), attempt, max)
			}
			onReasoning(notice)
		}
	}
	return retrier
}

func (r *modelCallRetrier) exhausted() bool {
	return r.used >= maxModelCallAttempts
}

func (r *modelCallRetrier) settle() {
	r.transition(retryEvSucceed)
}

func (r *modelCallRetrier) singleStream(ctx context.Context, provider Provider, request qgruntime.CompletionRequest) (<-chan qgruntime.StreamEvent, error) {
	r.used++
	trace.FromContext(ctx).Counter(trace.CounterModelRequests, 1)
	stream, err := provider.StreamCompletion(providerio.WithCallerRetry(ctx), request)
	if err == nil {
		r.settle()
		return stream, nil
	}
	return nil, err
}

func (r *modelCallRetrier) openStream(ctx context.Context, provider Provider, request qgruntime.CompletionRequest) (<-chan qgruntime.StreamEvent, error) {
	for {
		stream, err := r.singleStream(ctx, provider, request)
		if err == nil {
			return stream, nil
		}
		proceed, waitErr := r.waitAfterError(ctx, err, false)
		if waitErr != nil {
			return nil, waitErr
		}
		if !proceed {
			return nil, err
		}
	}
}

func (r *modelCallRetrier) waitAfterError(ctx context.Context, err error, discarded bool) (bool, error) {
	if err == nil {
		return false, nil
	}
	if ctx.Err() != nil {
		r.transition(retryEvCancel)
		return false, ctx.Err()
	}
	if !isRetryableModelError(ctx, err) {
		r.transition(retryEvNonRetryable)
		return false, nil
	}
	if r.exhausted() {
		r.transition(retryEvExhausted)
		msg := err.Error()
		return false, fmt.Errorf("%s (%d/%d tentativas)", msg, maxModelCallAttempts, maxModelCallAttempts)
	}
	retryAfter := time.Duration(0)
	var statusErr *providerio.StatusError
	if errors.As(err, &statusErr) {
		retryAfter = statusErr.RetryAfter
	}
	if retryAfter <= 0 {
		retryAfter = parseRetryAfterHint(strings.ToLower(err.Error()))
	}
	wait := r.jitter(autoRetryDelay(r.used, retryAfter))
	attempt := r.used + 1
	summary := shortRetrySummary(err.Error())
	if r.notify != nil {
		r.notify(attempt, maxModelCallAttempts, wait, err.Error(), discarded)
	}
	if !r.transition(retryEvSchedule) {
		msg := err.Error()
		return false, fmt.Errorf("%s (%d/%d tentativas)", msg, maxModelCallAttempts, maxModelCallAttempts)
	}
	if r.onWait != nil {
		r.onWait(RetryWaitInfo{
			Attempt:         attempt,
			MaxAttempts:     maxModelCallAttempts,
			Wait:            wait,
			Summary:         summary,
			DiscardedOutput: discarded,
			Active:          true,
		})
	}
	trace.FromContext(ctx).Counter(trace.CounterReconnectCount, 1)
	if sleepErr := r.sleep(ctx, wait); sleepErr != nil {
		r.transition(retryEvSleepAbort)
		if ctxErr := ctx.Err(); ctxErr != nil {
			return false, ctxErr
		}
		return false, sleepErr
	}
	return true, nil
}

func sleepWithContext(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
