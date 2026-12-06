package cron

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

type Schedule struct {
	minute  uint64
	hour    uint64
	dom     uint64
	month   uint64
	dow     uint64
	domStar bool
	dowStar bool
	expr    string
}

func full(min, max int) uint64 {
	var m uint64
	for n := min; n <= max; n++ {
		m |= 1 << uint(n)
	}
	return m
}

var monthNames = map[string]int{"jan": 1, "feb": 2, "mar": 3, "apr": 4, "may": 5, "jun": 6, "jul": 7, "aug": 8, "sep": 9, "oct": 10, "nov": 11, "dec": 12}
var dowNames = map[string]int{"sun": 0, "mon": 1, "tue": 2, "wed": 3, "thu": 4, "fri": 5, "sat": 6}

func Parse(expr string) (Schedule, error) {
	fields := strings.Fields(strings.TrimSpace(expr))
	if len(fields) != 5 {
		return Schedule{}, fmt.Errorf("cron expression must have 5 fields (minute hour day-of-month month day-of-week), got %d", len(fields))
	}
	var s Schedule
	var err error
	if s.minute, _, err = parseField(fields[0], 0, 59, nil); err != nil {
		return Schedule{}, fmt.Errorf("minute field: %w", err)
	}
	if s.hour, _, err = parseField(fields[1], 0, 23, nil); err != nil {
		return Schedule{}, fmt.Errorf("hour field: %w", err)
	}
	if s.dom, s.domStar, err = parseField(fields[2], 1, 31, nil); err != nil {
		return Schedule{}, fmt.Errorf("day-of-month field: %w", err)
	}
	if s.month, _, err = parseField(fields[3], 1, 12, monthNames); err != nil {
		return Schedule{}, fmt.Errorf("month field: %w", err)
	}
	if s.dow, s.dowStar, err = parseField(fields[4], 0, 7, dowNames); err != nil {
		return Schedule{}, fmt.Errorf("day-of-week field: %w", err)
	}
	if s.dow&(1<<7) != 0 {
		s.dow = (s.dow &^ (1 << 7)) | 1
	}
	s.expr = strings.Join(fields, " ")
	return s, nil
}

func parseField(field string, min, max int, names map[string]int) (uint64, bool, error) {
	if field == "*" {
		return full(min, max), true, nil
	}
	var set uint64
	for _, item := range strings.Split(field, ",") {
		if item == "" {
			return 0, false, fmt.Errorf("empty list element in %q", field)
		}
		bitsForItem, err := parseItem(item, min, max, names)
		if err != nil {
			return 0, false, err
		}
		set |= bitsForItem
	}
	return set, false, nil
}

func parseItem(item string, min, max int, names map[string]int) (uint64, error) {
	rangePart := item
	step := 1
	if slash := strings.IndexByte(item, '/'); slash >= 0 {
		rangePart = item[:slash]
		stepStr := item[slash+1:]
		n, err := strconv.Atoi(stepStr)
		if err != nil || n <= 0 {
			return 0, fmt.Errorf("invalid step %q in %q", stepStr, item)
		}
		step = n
	}

	var lo, hi int
	switch {
	case rangePart == "*":
		lo, hi = min, max
	case strings.IndexByte(rangePart, '-') >= 0:
		dash := strings.IndexByte(rangePart, '-')
		var err error
		if lo, err = parseValue(rangePart[:dash], min, max, names); err != nil {
			return 0, err
		}
		if hi, err = parseValue(rangePart[dash+1:], min, max, names); err != nil {
			return 0, err
		}
		if lo > hi {
			return 0, fmt.Errorf("range start %d after end %d in %q", lo, hi, item)
		}
	default:
		v, err := parseValue(rangePart, min, max, names)
		if err != nil {
			return 0, err
		}
		lo = v
		if step > 1 {
			hi = max
		} else {
			hi = v
		}
	}

	var set uint64
	for n := lo; n <= hi; n += step {
		set |= 1 << uint(n)
	}
	return set, nil
}

func parseValue(tok string, min, max int, names map[string]int) (int, error) {
	tok = strings.TrimSpace(tok)
	if names != nil {
		if v, ok := names[strings.ToLower(tok)]; ok {
			return v, nil
		}
	}
	n, err := strconv.Atoi(tok)
	if err != nil {
		return 0, fmt.Errorf("invalid value %q (expected %d-%d or a name)", tok, min, max)
	}
	if n < min || n > max {
		return 0, fmt.Errorf("value %d out of range %d-%d", n, min, max)
	}
	return n, nil
}

const nextSearchYears = 9

func (s Schedule) Next(after time.Time) time.Time {
	loc := after.Location()
	t := after.Truncate(time.Minute).Add(time.Minute)
	yearCap := after.Year() + nextSearchYears
	for t.Year() <= yearCap {
		start := t
		switch {
		case !has(s.month, int(t.Month())):
			t = time.Date(t.Year(), t.Month()+1, 1, 0, 0, 0, 0, loc)
		case !s.dayMatches(t):
			t = time.Date(t.Year(), t.Month(), t.Day()+1, 0, 0, 0, 0, loc)
		case !has(s.hour, t.Hour()):
			t = time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), 0, 0, 0, loc).Add(time.Hour)
		case !has(s.minute, t.Minute()):
			t = t.Add(time.Minute)
		default:
			if sameWallClockMinute(t, after) && after.Truncate(time.Minute).Equal(after) {
				t = t.Add(time.Minute)
			} else {
				return t
			}
		}
		if !t.After(start) {
			t = start.Add(time.Minute)
		}
	}
	return time.Time{}
}

func sameWallClockMinute(a, b time.Time) bool {
	ay, am, ad := a.Date()
	by, bm, bd := b.Date()
	return ay == by && am == bm && ad == bd && a.Hour() == b.Hour() && a.Minute() == b.Minute()
}

func has(set uint64, n int) bool { return set&(1<<uint(n)) != 0 }

func (s Schedule) dayMatches(t time.Time) bool {
	domMatch := has(s.dom, t.Day())
	dowMatch := has(s.dow, int(t.Weekday()))
	switch {
	case s.domStar && s.dowStar:
		return true
	case s.domStar:
		return dowMatch
	case s.dowStar:
		return domMatch
	default:
		return domMatch || dowMatch
	}
}
