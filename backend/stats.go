package main

import (
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

const cpuSampleEvery = 5 * time.Second

var (
	serverStart   = time.Now()
	cpuPercent    atomic.Uint64 // math.Float64bits of the host CPU use between the last two samples
	hostStatsOnce sync.Once     // the stats endpoint is polled: log a /proc problem once, not every time
)

// sampleCPU keeps cpuPercent up to date from /proc/stat; it stays 0 until the second sample.
func sampleCPU(every time.Duration) {
	var lastIdle, lastTotal uint64
	for t := time.NewTicker(every); ; <-t.C {
		b, err := os.ReadFile("/proc/stat")
		var idle, total uint64
		if err == nil {
			idle, total, err = parseCPU(string(b))
		}
		if err != nil {
			slog.Warn("cpu stats disabled", "err", err)
			return
		}
		if lastTotal != 0 && total > lastTotal {
			busy := 1 - float64(idle-lastIdle)/float64(total-lastTotal)
			cpuPercent.Store(math.Float64bits(100 * busy))
		}
		lastIdle, lastTotal = idle, total
	}
}

// parseCPU returns idle (idle+iowait) and total jiffies from the "cpu" line of /proc/stat.
// guest and guest_nice are left out: they are already counted in user and nice.
func parseCPU(stat string) (idle, total uint64, err error) {
	line, _, _ := strings.Cut(stat, "\n")
	f := strings.Fields(line)
	if len(f) < 9 || f[0] != "cpu" {
		return 0, 0, errors.New("/proc/stat: no cpu line")
	}
	for i, s := range f[1:9] {
		n, err := strconv.ParseUint(s, 10, 64)
		if err != nil {
			return 0, 0, fmt.Errorf("/proc/stat: %w", err)
		}
		total += n
		if i == 3 || i == 4 { // idle, iowait
			idle += n
		}
	}
	return idle, total, nil
}

// procKB returns the "<key>: <n> kB" value of /proc/meminfo or /proc/self/status, in bytes.
func procKB(text, key string) (uint64, error) {
	for _, line := range strings.Split(text, "\n") {
		if v, ok := strings.CutPrefix(line, key+":"); ok {
			n, err := strconv.ParseUint(strings.TrimSuffix(strings.TrimSpace(v), " kB"), 10, 64)
			if err != nil {
				return 0, fmt.Errorf("%s: %w", key, err)
			}
			return n * 1024, nil
		}
	}
	return 0, fmt.Errorf("%s not found", key)
}

// parseFloats returns the first n fields of text as numbers (/proc/loadavg, /proc/uptime).
func parseFloats(text string, n int) ([]float64, error) {
	f := strings.Fields(text)
	if len(f) < n {
		return nil, fmt.Errorf("want %d numbers, got %q", n, text)
	}
	out := make([]float64, n)
	for i := range out {
		v, err := strconv.ParseFloat(f[i], 64)
		if err != nil {
			return nil, err
		}
		out[i] = v
	}
	return out, nil
}

type hostStats struct {
	CPUPercent     float64 `json:"cpuPercent"`
	MemTotalBytes  uint64  `json:"memTotalBytes"`
	MemUsedBytes   uint64  `json:"memUsedBytes"`
	Load1          float64 `json:"load1"`
	Load5          float64 `json:"load5"`
	Load15         float64 `json:"load15"`
	UptimeSec      int64   `json:"uptimeSec"`
	DiskTotalBytes uint64  `json:"diskTotalBytes"`
	DiskFreeBytes  uint64  `json:"diskFreeBytes"`
	NumCPU         int     `json:"numCPU"`
}

type serverStats struct {
	PID        int    `json:"pid"`
	UptimeSec  int64  `json:"uptimeSec"`
	RSSBytes   uint64 `json:"rssBytes"`
	HeapBytes  uint64 `json:"heapBytes"`
	Goroutines int    `json:"goroutines"`
	GoVersion  string `json:"goVersion"`
}

type runStats struct {
	Total              int   `json:"total"`
	Today              int   `json:"today"`
	FailedToday        int   `json:"failedToday"`
	Active             int   `json:"active"`
	AvgDurationMsToday int64 `json:"avgDurationMsToday"`
}

// readHost fills what it can; a field it cannot read stays 0 and its error is returned.
func readHost(dataDir string) (hostStats, error) {
	h := hostStats{CPUPercent: math.Float64frombits(cpuPercent.Load()), NumCPU: runtime.NumCPU()}
	var errs []error
	read := func(path string, parse func(string) error) {
		b, err := os.ReadFile(path)
		if err == nil {
			err = parse(string(b))
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", path, err))
		}
	}
	read("/proc/meminfo", func(s string) error {
		total, err := procKB(s, "MemTotal")
		if err != nil {
			return err
		}
		avail, err := procKB(s, "MemAvailable")
		if err != nil {
			return err
		}
		h.MemTotalBytes, h.MemUsedBytes = total, total-min(avail, total)
		return nil
	})
	read("/proc/loadavg", func(s string) error {
		f, err := parseFloats(s, 3)
		if err == nil {
			h.Load1, h.Load5, h.Load15 = f[0], f[1], f[2]
		}
		return err
	})
	read("/proc/uptime", func(s string) error {
		f, err := parseFloats(s, 1)
		if err == nil {
			h.UptimeSec = int64(f[0])
		}
		return err
	})
	var st syscall.Statfs_t
	if err := syscall.Statfs(dataDir, &st); err != nil {
		errs = append(errs, fmt.Errorf("statfs: %w", err))
	} else {
		h.DiskTotalBytes, h.DiskFreeBytes = st.Blocks*uint64(st.Bsize), st.Bavail*uint64(st.Bsize)
	}
	return h, errors.Join(errs...)
}

func readServer() (serverStats, error) {
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	s := serverStats{PID: os.Getpid(), UptimeSec: int64(time.Since(serverStart).Seconds()), HeapBytes: m.HeapAlloc,
		Goroutines: runtime.NumGoroutine(), GoVersion: runtime.Version()}
	b, err := os.ReadFile("/proc/self/status")
	if err == nil {
		s.RSSBytes, err = procKB(string(b), "VmRSS")
	}
	return s, err
}

// countRuns counts all runs and those started since local midnight of now.
func countRuns(runs []RunSummary, active int, now time.Time) runStats {
	y, m, d := now.Date()
	midnight := time.Date(y, m, d, 0, 0, 0, 0, now.Location())
	rs := runStats{Total: len(runs), Active: active}
	var ms int64
	for _, r := range runs {
		if r.StartedAt.Before(midnight) {
			continue
		}
		rs.Today++
		ms += r.DurationMs
		if r.Status == "failed" {
			rs.FailedToday++
		}
	}
	if rs.Today > 0 {
		rs.AvgDurationMsToday = ms / int64(rs.Today)
	}
	return rs
}

func (h *api) stats(w http.ResponseWriter, r *http.Request) {
	runs, err := h.s.RunIndex()
	if err != nil {
		internalError(w, err)
		return
	}
	procs, err := h.s.ListProcesses()
	if err != nil {
		internalError(w, err)
		return
	}
	host, herr := readHost(h.s.dir)
	server, serr := readServer()
	if err := errors.Join(herr, serr); err != nil {
		hostStatsOnce.Do(func() { slog.Warn("stats incomplete (fields left at 0)", "err", err) })
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"host":      host,
		"server":    server,
		"runs":      countRuns(runs, len(h.s.active.list()), time.Now()),
		"processes": len(procs),
	})
}
