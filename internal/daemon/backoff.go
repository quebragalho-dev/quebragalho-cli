package daemon

import (
	"math/rand"
	"time"
)

const (
	backoffUnit = time.Second
	backoffCap  = 5 * time.Minute
)

func backoffBase(attempt int) time.Duration {
	if attempt <= 0 {
		return backoffUnit
	}
	d := backoffUnit
	for i := 0; i < attempt; i++ {
		d *= 2
		if d >= backoffCap {
			return backoffCap
		}
	}
	return d
}

func BackoffWithJitter(attempt int) time.Duration {
	base := backoffBase(attempt)
	factor := 0.5 + rand.Float64() //nolint:gosec // jitter, not security-sensitive
	return time.Duration(float64(base) * factor)
}
