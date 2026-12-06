package trace

import (
	"sort"
	"sync"
	"time"
)

type Recorder struct {
	mu                  sync.Mutex
	tr                  TurnTrace
	cursor              time.Time
	started             bool
	finished            bool
	firstTokenStamped   bool
	firstVisibleStamped bool
	firstActionStamped  bool
}

const maxTaskStateEvents = 128

func NewRecorder(sessionID, runID, profile string) *Recorder {
	return &Recorder{tr: TurnTrace{
		SessionID: sessionID,
		RunID:     runID,
		Profile:   profile,
	}}
}

func (r *Recorder) Start() {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.started {
		return
	}
	r.started = true
	r.tr.StartedAt = time.Now()
}

type SpanHandle struct {
	recorder *Recorder
	name     string
	start    time.Time
	once     sync.Once
}

func (s *SpanHandle) End() {
	if s == nil || s.recorder == nil {
		return
	}
	s.once.Do(func() {
		s.recorder.addOccurrence(s.name, s.start, time.Now())
	})
}

func (r *Recorder) Span(name string) *SpanHandle {
	if r == nil {
		return nil
	}
	return &SpanHandle{recorder: r, name: name, start: time.Now()}
}

func (r *Recorder) RecordSpan(name string, d time.Duration) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.finished {
		return
	}
	start := r.cursor
	if start.IsZero() {
		start = r.tr.StartedAt
	}
	if start.IsZero() {
		start = time.Now()
	}
	end := start.Add(d)
	r.cursor = end
	r.tr.Spans = append(r.tr.Spans, Span{Name: name, Start: start, End: end, Duration: d})
}

func (r *Recorder) Counter(name string, n int64) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.finished {
		return
	}
	r.addCounterLocked(name, n)
}

func (r *Recorder) StampFirstToken() {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.finished || r.firstTokenStamped {
		return
	}
	r.firstTokenStamped = true
	r.tr.FirstTokenAt = time.Now()
}

func (r *Recorder) StampFirstVisibleEvent() {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.finished || r.firstVisibleStamped {
		return
	}
	r.firstVisibleStamped = true
	r.tr.FirstVisibleEventAt = time.Now()
}

func (r *Recorder) StampFirstUsefulAction() {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.finished || r.firstActionStamped {
		return
	}
	r.firstActionStamped = true
	r.tr.FirstUsefulActionAt = time.Now()
}

func (r *Recorder) EmitPrefixHash(p PrefixHash) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.finished {
		return
	}
	r.tr.PrefixHashes = append(r.tr.PrefixHashes, p)
}

func (r *Recorder) EmitOutputBudget(event OutputBudgetEvent) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.finished {
		return
	}
	r.tr.OutputBudgets = append(r.tr.OutputBudgets, event)
}

func (r *Recorder) EmitTaskState(event TaskStateEvent) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.finished {
		return
	}
	if len(r.tr.TaskStates) < maxTaskStateEvents {
		r.tr.TaskStates = append(r.tr.TaskStates, event)
		return
	}
	r.tr.TaskStates[len(r.tr.TaskStates)-1] = event
}

func (r *Recorder) Finish() *TurnTrace {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.finished {
		r.finished = true
		r.tr.CompletedAt = time.Now()
		deriveNesting(r.tr.Spans)
	}
	snap := r.tr
	snap.Spans = append([]Span(nil), r.tr.Spans...)
	snap.Counters = append([]Counter(nil), r.tr.Counters...)
	snap.PrefixHashes = append([]PrefixHash(nil), r.tr.PrefixHashes...)
	snap.OutputBudgets = append([]OutputBudgetEvent(nil), r.tr.OutputBudgets...)
	snap.TaskStates = append([]TaskStateEvent(nil), r.tr.TaskStates...)
	return &snap
}

func (r *Recorder) addOccurrence(name string, start, end time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.finished {
		return
	}
	d := end.Sub(start)
	if d < 0 {
		d = 0
	}
	r.tr.Spans = append(r.tr.Spans, Span{Name: name, Start: start, End: end, Duration: d})
}

func (r *Recorder) addCounterLocked(name string, n int64) {
	for i := range r.tr.Counters {
		if r.tr.Counters[i].Name == name {
			r.tr.Counters[i].Value += n
			return
		}
	}
	r.tr.Counters = append(r.tr.Counters, Counter{Name: name, Value: n})
}

type interval struct{ start, end time.Time }

func deriveNesting(spans []Span) {
	parent := make([]int, len(spans))
	for i := range parent {
		parent[i] = -1
	}
	for i, a := range spans {
		if a.Start.IsZero() || a.End.IsZero() {
			continue
		}
		bestIdx := -1
		bestDur := time.Duration(0)
		for j, b := range spans {
			if i == j || b.Start.IsZero() || b.End.IsZero() {
				continue
			}
			contained := !a.Start.Before(b.Start) && !a.End.After(b.End)
			if !contained {
				continue
			}
			strict := a.Start.After(b.Start) || a.End.Before(b.End)
			if !strict && j >= i {
				continue
			}
			bd := b.End.Sub(b.Start)
			if bestIdx == -1 || bd < bestDur {
				bestIdx = j
				bestDur = bd
			}
		}
		parent[i] = bestIdx
	}
	for i := range spans {
		if spans[i].Start.IsZero() || spans[i].End.IsZero() {
			spans[i].Exclusive = spans[i].Duration
			continue
		}
		var children []interval
		for j := range spans {
			if parent[j] == i {
				children = append(children, interval{spans[j].Start, spans[j].End})
			}
		}
		exclusive := spans[i].Duration - unionOf(children)
		if exclusive < 0 {
			exclusive = 0
		}
		spans[i].Exclusive = exclusive
		if parent[i] != -1 {
			spans[i].Parent = spans[parent[i]].Name
		}
	}
}

func unionIntervalDuration(spans []Span) time.Duration {
	var intervals []interval
	for _, s := range spans {
		if s.Start.IsZero() || s.End.IsZero() || s.End.Before(s.Start) {
			continue
		}
		intervals = append(intervals, interval{s.Start, s.End})
	}
	return unionOf(intervals)
}

func unionOf(intervals []interval) time.Duration {
	if len(intervals) == 0 {
		return 0
	}
	sort.Slice(intervals, func(i, j int) bool { return intervals[i].start.Before(intervals[j].start) })
	var total time.Duration
	cur := intervals[0]
	for _, iv := range intervals[1:] {
		if !iv.start.After(cur.end) {
			if iv.end.After(cur.end) {
				cur.end = iv.end
			}
			continue
		}
		total += cur.end.Sub(cur.start)
		cur = iv
	}
	total += cur.end.Sub(cur.start)
	return total
}
