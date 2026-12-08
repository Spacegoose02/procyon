package backups

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Schedule is a parsed 5-field cron expression (minute hour day-of-month
// month day-of-week), evaluated in the server's local time zone. It also
// accepts @hourly, @daily, @weekly and @monthly.
type Schedule struct {
	expr                     string
	min, hour, dom, mon, dow uint64 // bit sets
	domAny, dowAny           bool
}

var cronAliases = map[string]string{
	"@hourly":   "0 * * * *",
	"@daily":    "0 0 * * *",
	"@midnight": "0 0 * * *",
	"@weekly":   "0 0 * * 0",
	"@monthly":  "0 0 1 * *",
}

// ParseSchedule parses a cron expression. An empty string is an error: a job
// without a schedule only runs when started by hand.
func ParseSchedule(expr string) (*Schedule, error) {
	expr = strings.Join(strings.Fields(expr), " ")
	src := expr
	if a, ok := cronAliases[strings.ToLower(expr)]; ok {
		expr = a
	}
	f := strings.Fields(expr)
	if len(f) != 5 {
		return nil, fmt.Errorf("schedule %q must have 5 fields: minute hour day month weekday", src)
	}
	s := &Schedule{expr: src}
	var err error
	parts := []struct {
		dst    *uint64
		lo, hi int
		name   string
	}{{&s.min, 0, 59, "minute"}, {&s.hour, 0, 23, "hour"}, {&s.dom, 1, 31, "day of month"}, {&s.mon, 1, 12, "month"}, {&s.dow, 0, 7, "weekday"}}
	for i, p := range parts {
		if *p.dst, err = parseField(f[i], p.lo, p.hi); err != nil {
			return nil, fmt.Errorf("schedule %q, %s: %v", src, p.name, err)
		}
	}
	if s.dow&(1<<7) != 0 { // 7 is Sunday too
		s.dow |= 1
	}
	s.domAny = f[2] == "*" || strings.HasPrefix(f[2], "*/")
	s.dowAny = f[4] == "*" || strings.HasPrefix(f[4], "*/")
	return s, nil
}

func parseField(f string, lo, hi int) (uint64, error) {
	var bits uint64
	for _, part := range strings.Split(f, ",") {
		step := 1
		if i := strings.IndexByte(part, '/'); i >= 0 {
			n, err := strconv.Atoi(part[i+1:])
			if err != nil || n < 1 || n > hi {
				return 0, fmt.Errorf("bad step in %q", part)
			}
			step, part = n, part[:i]
		}
		a, b := lo, hi
		if part != "*" {
			r := strings.SplitN(part, "-", 2)
			var err error
			if a, err = strconv.Atoi(r[0]); err != nil {
				return 0, fmt.Errorf("bad value %q", part)
			}
			b = a
			if len(r) == 2 {
				if b, err = strconv.Atoi(r[1]); err != nil {
					return 0, fmt.Errorf("bad range %q", part)
				}
			} else if step > 1 {
				b = hi // "5/15" means from 5, every 15
			}
		}
		if a < lo || b > hi || a > b {
			return 0, fmt.Errorf("%q is out of range %d-%d", part, lo, hi)
		}
		for v := a; v <= b; v += step {
			bits |= 1 << uint(v)
		}
	}
	return bits, nil
}

func has(bits uint64, v int) bool { return bits&(1<<uint(v)) != 0 }

// Match reports whether the schedule fires in t's minute.
func (s *Schedule) Match(t time.Time) bool {
	if !has(s.min, t.Minute()) || !has(s.hour, t.Hour()) || !has(s.mon, int(t.Month())) {
		return false
	}
	dom, dow := has(s.dom, t.Day()), has(s.dow, int(t.Weekday()))
	switch {
	case s.domAny && s.dowAny:
		return true
	case s.domAny:
		return dow
	case s.dowAny:
		return dom
	default: // both restricted: classic cron matches either
		return dom || dow
	}
}

// Next returns the first time after t that the schedule fires, or the zero
// time if there is none within ~4 years (e.g. 31 February).
func (s *Schedule) Next(t time.Time) time.Time {
	t = t.Truncate(time.Minute).Add(time.Minute)
	end := t.AddDate(4, 0, 1)
	for t.Before(end) {
		if !has(s.mon, int(t.Month())) {
			t = time.Date(t.Year(), t.Month()+1, 1, 0, 0, 0, 0, t.Location())
			continue
		}
		if !s.dayOK(t) {
			t = time.Date(t.Year(), t.Month(), t.Day()+1, 0, 0, 0, 0, t.Location())
			continue
		}
		if !has(s.hour, t.Hour()) {
			t = time.Date(t.Year(), t.Month(), t.Day(), t.Hour()+1, 0, 0, 0, t.Location())
			continue
		}
		if has(s.min, t.Minute()) {
			return t
		}
		t = t.Add(time.Minute)
	}
	return time.Time{}
}

func (s *Schedule) dayOK(t time.Time) bool {
	dom, dow := has(s.dom, t.Day()), has(s.dow, int(t.Weekday()))
	switch {
	case s.domAny && s.dowAny:
		return true
	case s.domAny:
		return dow
	case s.dowAny:
		return dom
	}
	return dom || dow
}

func single(bits uint64, lo, hi int) (int, bool) {
	v, n := -1, 0
	for i := lo; i <= hi; i++ {
		if has(bits, i) {
			v, n = i, n+1
		}
	}
	return v, n == 1
}

func full(bits uint64, lo, hi int) bool {
	for i := lo; i <= hi; i++ {
		if !has(bits, i) {
			return false
		}
	}
	return true
}

var weekdays = []string{"Sunday", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday"}

// Describe returns a short English description such as "Every day at 04:00".
// Expressions it can't put into words are returned as "Cron: <expr>".
func (s *Schedule) Describe() string {
	m, oneMin := single(s.min, 0, 59)
	h, oneHour := single(s.hour, 0, 23)
	allMon := full(s.mon, 1, 12)
	if !oneMin || !allMon {
		return "Cron: " + s.expr
	}
	at := fmt.Sprintf("%02d:%02d", h, m)
	switch {
	case full(s.hour, 0, 23) && s.domAny && s.dowAny:
		return fmt.Sprintf("Every hour at :%02d", m)
	case !oneHour:
		if s.domAny && s.dowAny {
			if step := hourStep(s.hour); step > 1 {
				return fmt.Sprintf("Every %d hours at :%02d", step, m)
			}
		}
		return "Cron: " + s.expr
	case s.domAny && s.dowAny:
		return "Every day at " + at
	case s.domAny:
		if d, ok := single(s.dow&0x7f, 0, 6); ok {
			return "Every " + weekdays[d] + " at " + at
		}
		if s.dow&0x7f == 0b0111110 {
			return "Weekdays at " + at
		}
		var names []string
		for i := 0; i < 7; i++ {
			if has(s.dow, i) {
				names = append(names, weekdays[i][:3])
			}
		}
		return strings.Join(names, ", ") + " at " + at
	case s.dowAny:
		if d, ok := single(s.dom, 1, 31); ok {
			return fmt.Sprintf("Day %d of every month at %s", d, at)
		}
	}
	return "Cron: " + s.expr
}

// hourStep returns n when the hour set is exactly 0, n, 2n, ... (n > 1).
func hourStep(bits uint64) int {
	for n := 2; n <= 12; n++ {
		var want uint64
		for v := 0; v <= 23; v += n {
			want |= 1 << uint(v)
		}
		if bits == want {
			return n
		}
	}
	return 0
}
