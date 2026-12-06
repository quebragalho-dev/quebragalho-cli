package cron

import (
	"testing"
	"time"
)

func mustParse(t *testing.T, expr string) Schedule {
	t.Helper()
	s, err := Parse(expr)
	if err != nil {
		t.Fatalf("Parse(%q): %v", expr, err)
	}
	return s
}

func TestNext(t *testing.T) {
	utc := time.UTC
	cases := []struct {
		expr  string
		after time.Time
		want  time.Time
	}{
		{"* * * * *", time.Date(2026, 6, 9, 10, 0, 30, 0, utc), time.Date(2026, 6, 9, 10, 1, 0, 0, utc)},
		{"*/15 * * * *", time.Date(2026, 6, 9, 10, 7, 0, 0, utc), time.Date(2026, 6, 9, 10, 15, 0, 0, utc)},
		{"0 * * * *", time.Date(2026, 6, 9, 10, 30, 0, 0, utc), time.Date(2026, 6, 9, 11, 0, 0, 0, utc)},
		{"0 9 * * *", time.Date(2026, 6, 9, 10, 0, 0, 0, utc), time.Date(2026, 6, 10, 9, 0, 0, 0, utc)},
		{"0 0 1 * *", time.Date(2026, 1, 31, 23, 59, 0, 0, utc), time.Date(2026, 2, 1, 0, 0, 0, 0, utc)},
		{"0 0 1 1 *", time.Date(2026, 6, 9, 0, 0, 0, 0, utc), time.Date(2027, 1, 1, 0, 0, 0, 0, utc)},
		{"0 0 * * MON", time.Date(2026, 6, 9, 12, 0, 0, 0, utc), time.Date(2026, 6, 15, 0, 0, 0, 0, utc)},
		{"0 0 1 * MON", time.Date(2026, 6, 9, 0, 0, 0, 0, utc), time.Date(2026, 6, 15, 0, 0, 0, 0, utc)},
	}
	for _, c := range cases {
		got := mustParse(t, c.expr).Next(c.after)
		if !got.Equal(c.want) {
			t.Fatalf("Next(%q, %v) = %v want %v", c.expr, c.after, got, c.want)
		}
	}
}

func TestNextImpossibleReturnsZero(t *testing.T) {
	got := mustParse(t, "0 0 30 2 *").Next(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
	if !got.IsZero() {
		t.Fatalf("impossible schedule should return qg time, got %v", got)
	}
}

func TestNextIsStrictlyAfter(t *testing.T) {
	at := time.Date(2026, 6, 9, 10, 0, 0, 0, time.UTC)
	got := mustParse(t, "0 * * * *").Next(at)
	if !got.After(at) {
		t.Fatalf("Next must be strictly after input; got %v for %v", got, at)
	}
}

func TestNextDSTSpringForwardTerminates(t *testing.T) {
	ny, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Skip("tzdata unavailable")
	}
	after := time.Date(2026, 3, 8, 0, 0, 0, 0, ny)
	done := make(chan time.Time, 1)
	go func() { done <- mustParse(t, "30 2 * * *").Next(after) }()
	select {
	case got := <-done:
		want := time.Date(2026, 3, 9, 2, 30, 0, 0, ny)
		if !got.Equal(want) {
			t.Fatalf("DST: Next = %v want %v", got, want)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Next did not terminate on a DST spring-forward gap (infinite loop)")
	}
}

func TestNextDSTFallBackDoesNotRepeatHour(t *testing.T) {
	ny, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Skip("tzdata unavailable")
	}
	firstFireEDT := time.Date(2026, 11, 1, 5, 30, 0, 0, time.UTC).In(ny)
	if h := firstFireEDT.Hour(); h != 1 {
		t.Fatalf("setup: expected 01:30 EDT, got hour %d (%s)", h, firstFireEDT)
	}

	got := mustParse(t, "30 1 * * *").Next(firstFireEDT)
	want := time.Date(2026, 11, 2, 1, 30, 0, 0, ny)
	if !got.Equal(want) {
		t.Fatalf("fall-back: Next = %v, want %v (must skip the repeated 01:30 EST)", got, want)
	}
}

func TestNextDSTFallBackReturnsRepeatedMinuteWhenAfterHasSubMinutePrecision(t *testing.T) {
	ny, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Skip("tzdata unavailable")
	}
	afterEDT := time.Date(2026, 11, 1, 5, 30, 30, 0, time.UTC).In(ny)

	got := mustParse(t, "30 1 * * *").Next(afterEDT)
	want := time.Date(2026, 11, 1, 6, 30, 0, 0, time.UTC)
	if !got.Equal(want) {
		t.Fatalf("sub-minute after: Next = %v, want %v (must return the repeated 01:30 EST, not skip to the next day)", got.UTC(), want)
	}
}

func TestNextLeapYearCenturyGap(t *testing.T) {
	got := mustParse(t, "0 0 29 2 *").Next(time.Date(2096, 3, 1, 0, 0, 0, 0, time.UTC))
	want := time.Date(2104, 2, 29, 0, 0, 0, 0, time.UTC)
	if !got.Equal(want) {
		t.Fatalf("leap-gap: Next = %v want %v", got, want)
	}
}
