package main

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestWaitSeconds(t *testing.T) {
	loc := time.FixedZone("X", 2*3600)
	now := time.Date(2026, 3, 31, 9, 59, 30, 400e6, loc) // the last day of a month
	for in, want := range map[[2]string]int{
		{"seconds", "5"}:     5,
		{"seconds", " 0 "}:   0,
		{"seconds", "3600"}:  3600,
		{"until", "10:00"}:   30, // 29.6 s, rounded up
		{"until", " 10:45 "}: 2730,
	} {
		got, err := waitSeconds(map[string]string{in[0]: in[1]}, now)
		if err != nil || got != want {
			t.Errorf("%v = %d, %v; want %d", in, got, err, want)
		}
	}
	// The next occurrence crosses midnight (and the month): 23:59:30 -> 00:30 is 1830 s.
	late := time.Date(2026, 3, 31, 23, 59, 30, 0, loc)
	if got, err := waitSeconds(map[string]string{"until": "00:30"}, late); err != nil || got != 1830 {
		t.Errorf("past midnight = %d, %v", got, err)
	}
	// Exactly now is the next day's occurrence.
	exact := time.Date(2026, 3, 31, 10, 0, 0, 0, loc)
	for in, want := range map[[2]string]string{
		{"until", "10:00"}:  "is 24h0m0s away, longer than the maximum wait of 3600 s",
		{"until", "09:59"}:  "is 23h59m0s away",
		{"until", "11:01"}:  "is 1h1m0s away",
		{"until", "25:00"}:  `until must be a time of day HH:MM, not "25:00"`,
		{"until", "10"}:     "until must be a time of day HH:MM",
		{"seconds", "3601"}: "seconds must be a whole number from 0 to 3600",
		{"seconds", "-1"}:   "seconds must be a whole number from 0 to 3600",
		{"seconds", "1.5"}:  "seconds must be a whole number",
		{"seconds", ""}:     "seconds must be a whole number",
	} {
		_, err := waitSeconds(map[string]string{in[0]: in[1]}, exact)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%v: err = %v, want %q", in, err, want)
		}
	}
	if _, err := waitSeconds(map[string]string{"until": "11:00"}, exact); err != nil {
		t.Errorf("exactly 3600 s: %v", err)
	}
	for _, in := range []map[string]string{{}, {"seconds": "1", "until": "10:00"}} {
		if _, err := waitSeconds(in, now); err == nil || !strings.Contains(err.Error(), "exactly one") {
			t.Errorf("%v: err = %v", in, err)
		}
	}
}

func TestWaitStep(t *testing.T) {
	waitUnit = time.Millisecond
	t.Cleanup(func() { waitUnit = time.Second })
	s := newStore(t, map[string]string{"n": "20"})
	t0 := time.Now()
	run, data := mustRun(t, s, oneStep(withIO("serviceTask", "t", `r:kind="wait"`, in("seconds", "data", "n"), out("waitedSec", "w"))))
	if run.Status != "ok" || data["w"] != "20" || time.Since(t0) < 20*time.Millisecond {
		t.Errorf("data=%v after %v run=%s", data, time.Since(t0), runJSON(t, run))
	}

	// Cancellation ends the wait at once.
	waitUnit = time.Hour
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error)
	go func() {
		_, err := waitStep(ctx, map[string]string{"seconds": "1"})
		done <- err
	}()
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Errorf("err = %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("wait did not stop on cancel")
	}
}

func TestWaitChecks(t *testing.T) {
	for io, want := range map[string]string{
		"": "set exactly one of the inputs seconds and until",
		in("seconds", "text", "5") + in("until", "text", "10:00"): "set exactly one",
		in("seconds", "text", "3601"):                             "seconds must be a whole number from 0 to 3600",
		in("seconds", "text", "${n}"):                             "",
		in("until", "text", "7pm"):                                "until must be a time of day HH:MM",
		in("until", "data", "t"):                                  "",
		in("until", "text", "23:15"):                              "",
	} {
		_, err := parseBPMN(oneStep(withIO("serviceTask", "t", `r:kind="wait"`, io)))
		if (want == "") != (err == nil) || (err != nil && !strings.Contains(err.Error(), want)) {
			t.Errorf("%s: err = %v, want %q", io, err, want)
		}
	}
}
