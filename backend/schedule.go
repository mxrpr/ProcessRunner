package main

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

const minTimerInterval = 30 * time.Second

// schedule is the parsed bpmn:timeCycle of a timer start event.
type schedule interface {
	// next returns the first firing time after t, or the zero time when there is none.
	next(t time.Time) time.Time
}

// parseSchedule parses a timeCycle: an interval in Go duration syntax (30s at least: 10m, 2h30m) or a cron
// expression of 5 fields (minute hour day-of-month month day-of-week) in the location of the time passed to next.
func parseSchedule(s string) (schedule, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil, errors.New("the schedule (timeCycle) is empty: use an interval such as 10m or a cron expression such as */5 * * * *")
	}
	if fields := strings.Fields(s); len(fields) == 5 {
		return parseCron(fields)
	} else if len(fields) > 1 {
		return nil, fmt.Errorf("schedule %q: a cron expression has 5 fields (minute hour day month weekday), not %d", s, len(fields))
	}
	d, err := time.ParseDuration(s)
	if err != nil {
		return nil, fmt.Errorf("schedule %q is neither an interval such as 10m nor a cron expression of 5 fields", s)
	}
	if d < minTimerInterval {
		return nil, fmt.Errorf("schedule %q: the interval must be at least %s", s, minTimerInterval)
	}
	return interval(d), nil
}

type interval time.Duration

func (d interval) next(t time.Time) time.Time { return t.Add(time.Duration(d)) }

// cron holds one bit per allowed value of each field.
type cron struct {
	minute, hour, dom, month, dow uint64
	// domAll and dowAll are set when the field starts with *: then only the other day field restricts the
	// days; when both are restricted, a day matching either one fires (as in Vixie cron).
	domAll, dowAll bool
}

var cronFields = []struct {
	name   string
	lo, hi int
}{{"minute", 0, 59}, {"hour", 0, 23}, {"day of month", 1, 31}, {"month", 1, 12}, {"day of week", 0, 7}}

func parseCron(fields []string) (schedule, error) {
	var bits [5]uint64
	for i, f := range fields {
		b, err := parseCronField(f, cronFields[i].lo, cronFields[i].hi)
		if err != nil {
			return nil, fmt.Errorf("cron %s field %q: %w", cronFields[i].name, f, err)
		}
		bits[i] = b
	}
	if bits[4]&(1<<7) != 0 { // 7 is Sunday too
		bits[4] |= 1
	}
	c := &cron{minute: bits[0], hour: bits[1], dom: bits[2], month: bits[3], dow: bits[4],
		domAll: strings.HasPrefix(fields[2], "*"), dowAll: strings.HasPrefix(fields[4], "*")}
	if c.next(time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)).IsZero() {
		return nil, fmt.Errorf("cron %q never fires", strings.Join(fields, " "))
	}
	return c, nil
}

// parseCronField parses a comma-separated list of *, n, a-b, each optionally with /step (n/step is n-hi/step).
func parseCronField(f string, lo, hi int) (uint64, error) {
	var bits uint64
	for _, part := range strings.Split(f, ",") {
		rng, stepText, hasStep := strings.Cut(part, "/")
		step := 1
		if hasStep {
			var err error
			if step, err = strconv.Atoi(stepText); err != nil || step < 1 {
				return 0, fmt.Errorf("step %q must be a whole number from 1", stepText)
			}
			// A step past hi matches only the first value anyway; one near MaxInt would overflow v below
			// into a negative shift.
			step = min(step, hi+1)
		}
		first, last := lo, hi
		if rng != "*" {
			a, b, isRange := strings.Cut(rng, "-")
			var err error
			if first, err = cronNum(a, lo, hi); err != nil {
				return 0, err
			}
			last = first
			if isRange {
				if last, err = cronNum(b, lo, hi); err != nil {
					return 0, err
				}
				if last < first {
					return 0, fmt.Errorf("range %s goes backwards", rng)
				}
			} else if hasStep {
				last = hi
			}
		}
		for v := first; v <= last; v += step {
			bits |= 1 << v
		}
	}
	return bits, nil
}

func cronNum(s string, lo, hi int) (int, error) {
	n, err := strconv.Atoi(s)
	if err != nil || n < lo || n > hi {
		return 0, fmt.Errorf("%q must be *, or a whole number from %d to %d", s, lo, hi)
	}
	return n, nil
}

func (c *cron) dayMatches(t time.Time) bool {
	dom, dow := c.dom&(1<<t.Day()) != 0, c.dow&(1<<int(t.Weekday())) != 0
	if c.domAll || c.dowAll {
		return dom && dow
	}
	return dom || dow
}

// next skips whole months, days and hours that cannot match, so it needs at most a few thousand steps; it
// gives up after 5 years (a date such as February 30 never comes).
func (c *cron) next(t time.Time) time.Time {
	t = t.Truncate(time.Minute).Add(time.Minute)
	for limit := t.AddDate(5, 0, 0); t.Before(limit); {
		switch {
		case c.month&(1<<int(t.Month())) == 0:
			t = time.Date(t.Year(), t.Month()+1, 1, 0, 0, 0, 0, t.Location())
		case !c.dayMatches(t):
			t = time.Date(t.Year(), t.Month(), t.Day()+1, 0, 0, 0, 0, t.Location())
		case c.hour&(1<<t.Hour()) == 0:
			t = time.Date(t.Year(), t.Month(), t.Day(), t.Hour()+1, 0, 0, 0, t.Location())
		case c.minute&(1<<t.Minute()) == 0:
			t = t.Add(time.Minute)
		default:
			return t
		}
	}
	return time.Time{}
}
