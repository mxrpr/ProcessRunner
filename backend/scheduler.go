package main

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"
)

// maxScheduledRun caps a scheduled run, which has no request to end it: the longest a step may take.
const maxScheduledRun = maxTimeoutSec * time.Second

// maxBackgroundRuns caps the timer and webhook runs in progress, of all processes together, so a burst of
// webhooks to many processes cannot start runs without limit. Beyond it a webhook gets 429 and a timer
// firing is skipped. Manual runs are not counted: each holds a request. Tests shrink it.
var maxBackgroundRuns = 32

// scheduler starts the runs of the processes with a timer start event and timerEnabled="true", and the
// webhook runs (webhook.go). Each run runs as the user who last saved the process (savedBy), with that
// user's current role.
type scheduler struct {
	s *Store
	a *Auth
	// ctx ends the webhook runs; main sets it to the server's context before the server starts.
	ctx context.Context

	mu      sync.Mutex
	timers  map[string]*timer // process id -> its timer, for the processes with a timer start event
	running map[string]bool   // process ids with a scheduled run in progress
	hooks   map[string]int    // process id -> its webhook runs in progress
	bg      int               // timer and webhook runs in progress, at most maxBackgroundRuns
	pruned  time.Time         // when tick last started prune
	closed  bool              // run is waiting for the runs to end: no new webhook run
	gen     int64             // s.procGen the timers were read at
	loaded  bool
	wg      sync.WaitGroup // scheduled and webhook runs in progress
}

// timer is one version of a timer process, parsed once.
type timer struct {
	p    Process
	g    *Graph
	next time.Time // the next firing; zero when the timer is disabled
}

func newScheduler(s *Store, a *Auth) *scheduler {
	return &scheduler{s: s, a: a, ctx: context.Background(), timers: map[string]*timer{}, running: map[string]bool{},
		hooks: map[string]int{}}
}

// run checks once a second until ctx ends, then waits for the scheduled and webhook runs, which end with it.
func (sc *scheduler) run(ctx context.Context) {
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for {
		sc.tick(ctx, time.Now())
		select {
		case <-ctx.Done():
			sc.mu.Lock()
			sc.closed = true // a webhook run must not join wg while it is waited for
			sc.mu.Unlock()
			sc.wg.Wait()
			return
		case <-t.C:
		}
	}
}

// tick re-reads the processes after a create, save or delete, starts the runs due at now in the
// background, and once per pruneEvery the deletion of old runs (retention.go). A firing is skipped while
// the previous scheduled run of the process is still running, and at maxBackgroundRuns timer and webhook
// runs in progress.
// Called from one goroutine only (run, or a test).
func (sc *scheduler) tick(ctx context.Context, now time.Time) {
	sc.sync(now)
	sc.mu.Lock()
	defer sc.mu.Unlock()
	if now.Sub(sc.pruned) >= pruneEvery {
		sc.pruned = now
		sc.wg.Add(1)
		go func() { // in the background: a first prune of a large backlog must not hold up the timers
			defer sc.wg.Done()
			sc.prune(ctx, now)
		}()
	}
	for id, t := range sc.timers {
		if t.next.IsZero() || now.Before(t.next) {
			continue
		}
		// From the due time, so an interval does not drift by the tick delay; after a missed firing (a
		// stalled server) from now, so missed firings do not run in a burst.
		if t.next = t.g.Timer.next(t.next); !t.next.After(now) {
			t.next = t.g.Timer.next(now)
		}
		if sc.running[id] {
			slog.Warn("scheduled run skipped: the previous one is still running", "process", id)
			continue
		}
		if sc.bg >= maxBackgroundRuns {
			slog.Warn("scheduled run skipped: too many timer and webhook runs are in progress", "process", id,
				"limit", maxBackgroundRuns)
			continue
		}
		sc.running[id] = true
		sc.bg++
		sc.wg.Add(1)
		go func() {
			defer sc.wg.Done()
			sc.fire(ctx, t.p, t.g)
			sc.mu.Lock()
			delete(sc.running, id)
			sc.bg--
			sc.mu.Unlock()
		}()
	}
}

// sync re-reads every process when one was created, saved or deleted since the last read. An unchanged
// process keeps its parsed version and next firing; a changed one is parsed again and its next firing counts
// from now. A read error keeps the old timers and is retried on the next tick.
func (sc *scheduler) sync(now time.Time) {
	gen := sc.s.procGen.Load() // read before the scan: a save during the scan makes the next tick read again
	sc.mu.Lock()
	old, fresh := sc.timers, sc.loaded && gen == sc.gen
	sc.mu.Unlock()
	if fresh {
		return
	}
	list, err := sc.s.ListProcesses()
	if err != nil {
		slog.Error("scheduler: list processes", "err", err)
		return
	}
	timers := map[string]*timer{}
	for _, item := range list {
		p, err := sc.s.GetProcess(item.ID)
		if errors.Is(err, ErrNotFound) { // deleted meanwhile
			continue
		}
		if err != nil {
			slog.Error("scheduler: read process", "process", item.ID, "err", err)
			return
		}
		if t := old[p.ID]; t != nil && t.p == p {
			timers[p.ID] = t
			continue
		}
		g, err := parseBPMN(p.XML)
		if err != nil || g.Timer == nil { // a stored process that no longer parses is not scheduled
			continue
		}
		t := &timer{p: p, g: g}
		if g.Settings["timerEnabled"] == "true" {
			t.next = g.Timer.next(now)
		}
		timers[p.ID] = t
	}
	sc.mu.Lock()
	sc.timers, sc.gen, sc.loaded = timers, gen, true
	sc.mu.Unlock()
}

// fire runs p (version g) as the user who last saved it, with that user's current role, and saves the run.
// It skips the run, at warn, when canRun gives a reason: a background run never gets more rights than its
// user has now.
func (sc *scheduler) fire(ctx context.Context, p Process, g *Graph) {
	script, err := reachesScript(sc.s, g)
	if err != nil {
		slog.Error("scheduled run: check for scripts", "process", p.ID, "err", err)
		return
	}
	admin, reason := canRun(sc.a.roleAt(p.SavedBy, p.SavedAt), script)
	if reason != nil {
		slog.Warn("scheduled run skipped", "process", p.ID, "savedBy", p.SavedBy, "reason", reason)
		return
	}
	ctx, cancel := context.WithTimeout(ctx, maxScheduledRun)
	defer cancel()
	run := execute(ctx, sc.s, g, p, "scheduler:"+p.SavedBy, admin, sc.a.adminAt)
	if err := sc.s.SaveRun(run); err != nil {
		slog.Error("save scheduled run", "run", run.ID, "process", p.ID, "err", err)
	}
}

// nextRun returns the next firing of process id, or nil when it has none (no timer, or disabled).
func (sc *scheduler) nextRun(id string) *time.Time {
	sc.mu.Lock()
	defer sc.mu.Unlock()
	if t := sc.timers[id]; t != nil && !t.next.IsZero() {
		next := t.next
		return &next
	}
	return nil
}
