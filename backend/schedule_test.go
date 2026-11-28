package main

import (
	"strings"
	"testing"
	"time"
)

func at(s string) time.Time {
	t, err := time.ParseInLocation("2006-01-02 15:04:05", s, time.UTC)
	if err != nil {
		panic(err)
	}
	return t
}

func TestCronNext(t *testing.T) {
	for _, c := range []struct{ expr, from, want string }{
		{"*/5 * * * *", "2026-11-27 10:03:20", "2026-11-27 10:05:00"},
		{"*/5 * * * *", "2026-11-27 10:55:00", "2026-11-27 11:00:00"}, // strictly after: across the hour
		{"* * * * *", "2026-11-27 23:59:59", "2026-11-28 00:00:00"},
		{"0 0 * * *", "2026-01-31 23:59:00", "2026-02-01 00:00:00"},  // across day and month
		{"30 9 1 * *", "2026-12-15 08:00:00", "2027-01-01 09:30:00"}, // across the year
		{"0 12 * * 1", "2026-11-26 13:00:00", "2026-11-30 12:00:00"}, // Thursday -> Monday
		{"0 8 * * 7", "2026-11-27 09:00:00", "2026-11-29 08:00:00"},  // 7 is Sunday
		{"0 8 * * 0", "2026-11-27 09:00:00", "2026-11-29 08:00:00"},
		{"0 0 13 * 5", "2026-11-01 00:00:00", "2026-11-06 00:00:00"}, // both day fields: the 13th or a Friday
		{"0 0 13 * 5", "2026-11-06 00:00:00", "2026-11-13 00:00:00"},
		{"0 0 13 * *", "2026-11-01 00:00:00", "2026-11-13 00:00:00"},
		{"0 0 */10 * *", "2026-11-01 00:00:00", "2026-11-11 00:00:00"}, // 1, 11, 21, 31
		{"0 0 */10 * *", "2026-11-21 00:00:00", "2026-12-01 00:00:00"}, // November has no 31st
		{"10-20/5 8-9 * * *", "2026-11-27 08:21:00", "2026-11-27 09:10:00"},
		{"0,30 * * * *", "2026-11-27 10:00:00", "2026-11-27 10:30:00"},
		{"15/20 * * * *", "2026-11-27 10:36:00", "2026-11-27 10:55:00"}, // 15, 35, 55
		{"0 0 1 6-8 *", "2026-11-27 10:00:00", "2027-06-01 00:00:00"},
		{"0 0 29 2 *", "2026-03-01 00:00:00", "2028-02-29 00:00:00"},
		{"0 9-17/4 * * 1-5", "2026-11-27 17:00:00", "2026-11-30 09:00:00"},              // 9, 13, 17 on weekdays
		{"*/60 * * * *", "2026-11-27 10:03:00", "2026-11-27 11:00:00"},                  // a step past 59: minute 0 only
		{"7/9223372036854775807 * * * *", "2026-11-27 10:03:00", "2026-11-27 10:07:00"}, // overflowed and panicked
	} {
		sc, err := parseSchedule(c.expr)
		if err != nil {
			t.Errorf("%s: %v", c.expr, err)
			continue
		}
		if got := sc.next(at(c.from)); !got.Equal(at(c.want)) {
			t.Errorf("%s after %s = %s, want %s", c.expr, c.from, got, c.want)
		}
	}
	// next uses the location of the time it gets (the server's local time).
	zone := time.FixedZone("UTC+2", 2*3600)
	sc, _ := parseSchedule("0 8 * * *")
	if got := sc.next(time.Date(2026, 11, 27, 7, 0, 0, 0, zone)); !got.Equal(time.Date(2026, 11, 27, 8, 0, 0, 0, zone)) {
		t.Errorf("in UTC+2: %s", got)
	}
}

func TestIntervalNext(t *testing.T) {
	for expr, want := range map[string]string{"30s": "2026-11-27 10:00:30", "10m": "2026-11-27 10:10:00",
		"2h30m": "2026-11-27 12:30:00", " 1h ": "2026-11-27 11:00:00"} {
		sc, err := parseSchedule(expr)
		if err != nil {
			t.Errorf("%q: %v", expr, err)
			continue
		}
		if got := sc.next(at("2026-11-27 10:00:00")); !got.Equal(at(want)) {
			t.Errorf("%q: next = %s, want %s", expr, got, want)
		}
	}
}

func TestParseScheduleErrors(t *testing.T) {
	for expr, want := range map[string]string{
		"":              "is empty",
		"29s":           "at least 30s",
		"-1h":           "at least 30s",
		"5":             "neither an interval",
		"every minute":  "a cron expression has 5 fields",
		"* * * *":       "a cron expression has 5 fields",
		"* * * * * *":   "a cron expression has 5 fields",
		"60 * * * *":    `minute field "60"`,
		"* 24 * * *":    `hour field "24"`,
		"* * 0 * *":     `day of month field "0"`,
		"* * * 13 *":    `month field "13"`,
		"* * * * 8":     `day of week field "8"`,
		"5-1 * * * *":   "range 5-1 goes backwards",
		"*/0 * * * *":   `step "0"`,
		"*/x * * * *":   `step "x"`,
		"a * * * *":     `"a" must be *, or a whole number from 0 to 59`,
		"1,2-x * * * *": `"x" must be *`,
		"0 0 31 4 *":    "never fires",
		"0 0 30 2 *":    "never fires",
	} {
		if _, err := parseSchedule(expr); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: err = %v, want %q", expr, err, want)
		}
	}
}

func TestParseTimerStart(t *testing.T) {
	timerDoc := func(cycle string) string {
		return doc(`<bpmn:startEvent id="start"><bpmn:timerEventDefinition id="td">`+cycle+`</bpmn:timerEventDefinition></bpmn:startEvent>`,
			stop, flow("start", "stop"))
	}
	g, err := parseBPMN(timerDoc(`<bpmn:timeCycle xsi:type="bpmn:tFormalExpression" xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance">*/5 * * * *</bpmn:timeCycle>`))
	if err != nil || g.Timer == nil {
		t.Fatalf("g = %+v, err = %v", g, err)
	}
	if got := g.Timer.next(at("2026-11-27 10:01:00")); !got.Equal(at("2026-11-27 10:05:00")) {
		t.Errorf("next = %s", got)
	}
	if g, err := parseBPMN(doc(start, stop, flow("start", "stop"))); err != nil || g.Timer != nil {
		t.Errorf("plain start: timer = %v, err = %v", g.Timer, err)
	}
	for cycle, want := range map[string]string{
		"": "is empty", "<bpmn:timeCycle>10s</bpmn:timeCycle>": "at least 30s",
		"<bpmn:timeCycle>61 * * * *</bpmn:timeCycle>": "minute field",
	} {
		if _, err := parseBPMN(timerDoc(cycle)); err == nil || !strings.Contains(err.Error(), `timer start "start": `) ||
			!strings.Contains(err.Error(), want) {
			t.Errorf("%q: err = %v, want %q", cycle, err, want)
		}
	}
	if _, err := parseBPMN(withSettings(timerDoc("<bpmn:timeCycle>1m</bpmn:timeCycle>"), `r:timerEnabled="yes"`)); err == nil ||
		!strings.Contains(err.Error(), "timerEnabled must be one of true, false") {
		t.Errorf("bad timerEnabled: %v", err)
	}
}
