package main

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

const maxWaitSec = 3600

// waitUnit is the unit of a wait step's seconds; tests shrink it.
var waitUnit = time.Second

// waitStep waits for the seconds input, or until the next occurrence of the until input, or until ctx ends.
func waitStep(ctx context.Context, in map[string]string) (map[string]string, error) {
	sec, err := waitSeconds(in, time.Now())
	if err != nil {
		return nil, err
	}
	t := time.NewTimer(time.Duration(sec) * waitUnit)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-t.C:
	}
	return map[string]string{"waitedSec": strconv.Itoa(sec)}, nil
}

// waitSeconds returns how long a wait step waits: the seconds input, or the time from now to the next
// occurrence of until (HH:MM in now's location, later than now), rounded up to whole seconds.
func waitSeconds(in map[string]string, now time.Time) (int, error) {
	s, hasSec := in["seconds"]
	u, hasUntil := in["until"]
	if hasSec == hasUntil {
		return 0, errors.New("set exactly one of the inputs seconds and until")
	}
	if hasSec {
		return parseWaitSeconds(s)
	}
	t, err := parseClock(u)
	if err != nil {
		return 0, err
	}
	next := time.Date(now.Year(), now.Month(), now.Day(), t.Hour(), t.Minute(), 0, 0, now.Location())
	if !next.After(now) {
		next = time.Date(now.Year(), now.Month(), now.Day()+1, t.Hour(), t.Minute(), 0, 0, now.Location())
	}
	d := next.Sub(now)
	sec := int((d + time.Second - 1) / time.Second)
	if sec > maxWaitSec {
		return 0, fmt.Errorf("until %s is %s away, longer than the maximum wait of %d s", strings.TrimSpace(u), d.Round(time.Second), maxWaitSec)
	}
	return sec, nil
}

func parseWaitSeconds(s string) (int, error) {
	n, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil || n < 0 || n > maxWaitSec {
		return 0, fmt.Errorf("seconds must be a whole number from 0 to %d, not %q", maxWaitSec, s)
	}
	return n, nil
}

// parseClock parses until: a time of day HH:MM.
func parseClock(s string) (time.Time, error) {
	t, err := time.Parse("15:04", strings.TrimSpace(s))
	if err != nil {
		return t, fmt.Errorf("until must be a time of day HH:MM, not %q", s)
	}
	return t, nil
}
