package main

import (
	"reflect"
	"testing"
)

func TestParseCPU(t *testing.T) {
	idle, total, err := parseCPU("cpu  100 5 50 800 20 3 2 1 7 0\ncpu0 1 2 3 4 5 6 7 8 9 10\n")
	if err != nil || idle != 820 || total != 981 {
		t.Errorf("idle=%d total=%d err=%v", idle, total, err)
	}
	if _, _, err := parseCPU("intr 1 2 3"); err == nil {
		t.Error("no cpu line: no error")
	}
}

func TestProcKB(t *testing.T) {
	meminfo := "MemTotal:       16318720 kB\nMemFree:         1000000 kB\nMemAvailable:    8159360 kB\n"
	if n, err := procKB(meminfo, "MemTotal"); err != nil || n != 16710369280 {
		t.Errorf("MemTotal = %d, %v", n, err)
	}
	if n, err := procKB(meminfo, "MemAvailable"); err != nil || n != 8355184640 {
		t.Errorf("MemAvailable = %d, %v", n, err)
	}
	status := "Name:\tbpmn-runner\nVmPeak:\t  900 kB\nVmRSS:\t   12345 kB\n"
	if n, err := procKB(status, "VmRSS"); err != nil || n != 12641280 {
		t.Errorf("VmRSS = %d, %v", n, err)
	}
	if _, err := procKB(status, "VmSwap"); err == nil {
		t.Error("missing key: no error")
	}
}

func TestParseFloats(t *testing.T) {
	if f, err := parseFloats("0.52 0.58 0.59 1/1171 123456\n", 3); err != nil || !reflect.DeepEqual(f, []float64{0.52, 0.58, 0.59}) {
		t.Errorf("loadavg = %v, %v", f, err)
	}
	if f, err := parseFloats("35123.45 120000.10\n", 1); err != nil || f[0] != 35123.45 {
		t.Errorf("uptime = %v, %v", f, err)
	}
	if _, err := parseFloats("1.0", 3); err == nil {
		t.Error("too few: no error")
	}
}
