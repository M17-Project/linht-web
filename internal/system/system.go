// Package system tells how the radio is doing and sets its clock.
package system

import (
	"context"
	"math"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"linht-web/internal/files"
	"linht-web/internal/web"
)

// System answers the requests about the radio as a whole.
type System struct {
	Version  string
	Hostname string
	Callsign func() string
	Slot     func() string

	mu      sync.Mutex // the battery is asked once for all pages
	battery Battery
	asked   time.Time
}

// Battery is what linht-chargerd knows.
type Battery struct {
	Percent  *float64 `json:"percent"` // nil: not known
	Volts    *float64 `json:"volts"`
	Charging bool     `json:"charging"`
}

const charger = "org.m17project.linht.Charger1"

func (s *System) power(ctx context.Context) Battery {
	s.mu.Lock()
	defer s.mu.Unlock()
	if time.Since(s.asked) < 4*time.Second {
		return s.battery
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	out, _ := exec.CommandContext(ctx, "busctl", "get-property", charger, "/org/m17project/linht/Charger1", charger,
		"StateOfChargePercent", "BatteryVoltage", "ChargeStatus").Output()
	s.battery, s.asked = parseBattery(string(out)), time.Now()
	return s.battery
}

// parseBattery reads the lines "d 66.8", "d 8.252" and `s "fast"`.
func parseBattery(out string) (b Battery) {
	lines := strings.Split(strings.TrimSpace(out), "\n")
	value := func(i int) *float64 {
		if i >= len(lines) {
			return nil
		}
		v, err := strconv.ParseFloat(strings.TrimPrefix(lines[i], "d "), 64)
		if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
			return nil
		}
		return &v
	}
	b.Percent, b.Volts = value(0), value(1)
	if len(lines) > 2 {
		switch strings.Trim(strings.TrimPrefix(lines[2], "s "), `"`) {
		case "trickle", "precharge", "fast", "taper", "top-off":
			b.Charging = true
		}
	}
	return b
}

// number returns the first number in a file.
func number(path string) float64 {
	data, _ := os.ReadFile(path)
	f := strings.Fields(string(data))
	if len(f) == 0 {
		return 0
	}
	v, _ := strconv.ParseFloat(f[0], 64)
	return v
}

func memory() (total, available uint64) {
	data, _ := os.ReadFile("/proc/meminfo")
	for _, line := range strings.Split(string(data), "\n") {
		f := strings.Fields(line)
		if len(f) < 2 {
			continue
		}
		kb, _ := strconv.ParseUint(f[1], 10, 64)
		switch f[0] {
		case "MemTotal:":
			total = kb << 10
		case "MemAvailable:":
			available = kb << 10
		}
	}
	return
}

func (s *System) status(ctx context.Context) any {
	total, available := memory()
	return struct {
		Hostname    string  `json:"hostname"`
		Callsign    string  `json:"callsign"`
		Version     string  `json:"version"`
		Slot        string  `json:"slot"`
		Time        int64   `json:"time"`   // ms
		Uptime      float64 `json:"uptime"` // s
		Load        float64 `json:"load"`   // of the last minute
		CPUs        int     `json:"cpus"`
		Temperature float64 `json:"temperature"` // °C, 0: not known
		MemTotal    uint64  `json:"mem_total"`
		MemFree     uint64  `json:"mem_free"`
		Free        uint64  `json:"free"` // in /home
		Battery     Battery `json:"battery"`
	}{s.Hostname, s.Callsign(), s.Version, s.Slot(), time.Now().UnixMilli(), number("/proc/uptime"), number("/proc/loadavg"),
		runtime.NumCPU(), number("/sys/class/thermal/thermal_zone0/temp") / 1000, total, available, files.Free("/home"), s.power(ctx)}
}

func setClock(ctx context.Context, ahead float64) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "linht-clock", "ahead", strconv.FormatFloat(ahead/1000, 'f', 6, 64)).CombinedOutput()
	if err != nil {
		return web.Errorf(http.StatusInternalServerError, "The clock was not set: %s", strings.TrimSpace(string(out)+" "+err.Error()))
	}
	return nil
}

// Routes adds the HTTP API.
func (s *System) Routes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/status", web.Handle(func(w http.ResponseWriter, r *http.Request) (any, error) {
		return s.status(r.Context()), nil
	}))
	// the page asks a few times and knows from the way there and back how far
	// this clock is ahead of its own
	mux.HandleFunc("GET /api/clock", web.Handle(func(w http.ResponseWriter, r *http.Request) (any, error) {
		return map[string]float64{"ms": float64(time.Now().UnixMicro()) / 1000}, nil
	}))
	mux.HandleFunc("POST /api/clock", web.Handle(func(w http.ResponseWriter, r *http.Request) (any, error) {
		var req struct {
			Ahead *float64 `json:"ahead_ms"`
		}
		if err := web.Decode(w, r, &req); err != nil {
			return nil, err
		}
		if req.Ahead == nil {
			return nil, web.Errorf(http.StatusBadRequest, "ahead_ms is missing")
		}
		return nil, setClock(r.Context(), *req.Ahead)
	}))
}
