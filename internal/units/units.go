// Package units lists and controls the linht-* services.
package units

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"os/exec"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"linht-web/internal/web"
)

const self = "linht-web.service"

var name = regexp.MustCompile(`^linht-[A-Za-z0-9_.@:-]+\.service$`)

// Unit is a service.
type Unit struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Active      string `json:"active"`  // active, inactive, failed, ...
	Sub         string `json:"sub"`     // running, exited, dead, ...
	Enabled     string `json:"enabled"` // enabled, disabled, static, ...
	Since       int64  `json:"since"`   // of the last start, ms, 0: not started
	PID         int    `json:"pid"`
	Memory      uint64 `json:"memory"`
	Restarts    int    `json:"restarts"`
}

// Services answers the requests about services.
type Services struct {
	// Deny returns why an action must not be done now, or nil
	Deny func(unit, action string) error
}

// Ctl runs systemctl and returns what it wrote as the error.
func Ctl(ctx context.Context, args ...string) error {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, "systemctl", args...).CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if msg == "" {
			msg = err.Error()
		}
		return web.Errorf(http.StatusInternalServerError, "systemctl %s: %s", args[0], msg)
	}
	return nil
}

// Active returns those of the services that run or are about to.
func Active(ctx context.Context, names ...string) []string {
	out, _ := exec.CommandContext(ctx, "systemctl", append([]string{"is-active"}, names...)...).Output()
	running := []string{}
	for i, state := range strings.Fields(string(out)) { // one line each
		switch state {
		case "active", "activating", "reloading", "deactivating":
			if i < len(names) {
				running = append(running, names[i])
			}
		}
	}
	return running
}

func list(ctx context.Context) ([]Unit, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	// the files, and what runs without one, such as an update
	names := map[string]bool{}
	for _, args := range [][]string{
		{"list-unit-files", "--type=service", "--no-legend", "--no-pager", "--plain", "linht-*"},
		{"list-units", "--all", "--type=service", "--no-legend", "--no-pager", "--plain", "linht-*"},
	} {
		out, err := exec.CommandContext(ctx, "systemctl", args...).Output()
		if err != nil && len(out) == 0 && args[0] == "list-units" {
			return nil, web.Errorf(http.StatusInternalServerError, "systemctl does not answer: %v", err)
		}
		for _, line := range strings.Split(string(out), "\n") {
			if f := strings.Fields(line); len(f) > 0 && name.MatchString(f[0]) && !strings.Contains(f[0], "@.") {
				names[f[0]] = true
			}
		}
	}
	units := []Unit{}
	if len(names) == 0 {
		return units, nil
	}
	args := []string{"show", "--timestamp=unix", "--property=Id,Description,LoadState,ActiveState,SubState," +
		"UnitFileState,MainPID,ActiveEnterTimestamp,NRestarts,MemoryCurrent"}
	for n := range names {
		args = append(args, n)
	}
	out, err := exec.CommandContext(ctx, "systemctl", args...).Output()
	if err != nil {
		return nil, web.Errorf(http.StatusInternalServerError, "systemctl show: %v", err)
	}
	for _, block := range strings.Split(strings.TrimSpace(string(out)), "\n\n") {
		p := map[string]string{}
		for _, line := range strings.Split(block, "\n") {
			k, v, _ := strings.Cut(line, "=")
			p[k] = v
		}
		if p["Id"] == "" || p["LoadState"] == "not-found" {
			continue
		}
		u := Unit{Name: p["Id"], Description: p["Description"], Active: p["ActiveState"], Sub: p["SubState"], Enabled: p["UnitFileState"]}
		if t, err := strconv.ParseInt(strings.TrimPrefix(p["ActiveEnterTimestamp"], "@"), 10, 64); err == nil {
			u.Since = t * 1000
		}
		u.PID, _ = strconv.Atoi(p["MainPID"])
		u.Restarts, _ = strconv.Atoi(p["NRestarts"])
		if m, err := strconv.ParseUint(p["MemoryCurrent"], 10, 64); err == nil && m < 1<<60 {
			u.Memory = m // "[not set]" or the highest number if unknown
		}
		units = append(units, u)
	}
	sort.Slice(units, func(i, j int) bool { return units[i].Name < units[j].Name })
	return units, nil
}

func (s *Services) act(r *http.Request) error {
	unit, action := r.PathValue("name"), r.PathValue("action")
	if !name.MatchString(unit) {
		return web.Errorf(http.StatusBadRequest, "%q is not a service of the radio", unit)
	}
	switch action {
	case "start", "stop", "restart", "enable", "disable":
	default:
		return web.Errorf(http.StatusBadRequest, "Unknown action %q", action)
	}
	if s.Deny != nil {
		if err := s.Deny(unit, action); err != nil {
			return err
		}
	}
	slog.Info("service", "name", unit, "action", action)
	args := []string{action, unit}
	if unit == self {
		args = []string{action, "--no-block", unit} // the answer still gets out
	}
	// goes on when the page is closed meanwhile
	return Ctl(context.WithoutCancel(r.Context()), args...)
}

// Line is a line of the log.
type Line struct {
	Time     int64  `json:"t"` // ms
	Priority int    `json:"p"` // 0 emergency ... 7 debug
	Text     string `json:"m"`
}

func parseLine(data []byte) (Line, bool) {
	var j struct {
		Time     string          `json:"__REALTIME_TIMESTAMP"`
		Priority string          `json:"PRIORITY"`
		Message  json.RawMessage `json:"MESSAGE"`
	}
	if json.Unmarshal(data, &j) != nil {
		return Line{}, false
	}
	l := Line{Priority: 6}
	if us, err := strconv.ParseInt(j.Time, 10, 64); err == nil {
		l.Time = us / 1000
	}
	if p, err := strconv.Atoi(j.Priority); err == nil {
		l.Priority = p
	}
	// text, or a list of bytes if it is not UTF-8
	var raw []int
	if json.Unmarshal(j.Message, &l.Text) != nil && json.Unmarshal(j.Message, &raw) == nil {
		b := make([]byte, len(raw))
		for i, c := range raw {
			b[i] = byte(c)
		}
		l.Text = strings.ToValidUTF8(string(b), "\uFFFD")
	}
	return l, true
}

// logs sends the last lines of the log and then each new one.
func (s *Services) logs(w http.ResponseWriter, r *http.Request) {
	unit := r.PathValue("name")
	if !name.MatchString(unit) {
		web.Fail(w, r, web.Errorf(http.StatusBadRequest, "%q is not a service of the radio", unit))
		return
	}
	lines, err := strconv.Atoi(r.URL.Query().Get("lines"))
	if err != nil || lines < 0 || lines > 5000 {
		lines = 200
	}
	// ends with the request
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	// Without a clock each start of the radio begins at the same time, and the
	// lines of earlier ones would come last.
	cmd := exec.CommandContext(ctx, "journalctl", "--unit="+unit, "--boot", "--lines="+strconv.Itoa(lines), "--follow",
		"--output=json", "--output-fields=MESSAGE,PRIORITY", "--no-pager")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.StdoutPipe()
	if err == nil {
		err = cmd.Start()
	}
	if err != nil {
		web.Fail(w, r, err)
		return
	}
	defer cmd.Wait()
	defer cancel()

	found := make(chan Line, 256)
	go func() {
		defer close(found)
		scan := bufio.NewScanner(out)
		scan.Buffer(make([]byte, 64<<10), 4<<20)
		for scan.Scan() {
			if l, ok := parseLine(scan.Bytes()); ok {
				select {
				case found <- l:
				case <-ctx.Done():
					return
				}
			}
		}
	}()

	events := web.NewEvents(w)
	ping := time.NewTicker(15 * time.Second)
	defer ping.Stop()
	for {
		select {
		case l, ok := <-found:
			if !ok {
				events.Send("end", strings.TrimSpace(stderr.String()))
				return
			}
			// all that is there goes out at once
			batch := []Line{l}
			for more := true; more && len(batch) < 200; {
				select {
				case l, ok := <-found:
					if more = ok; ok {
						batch = append(batch, l)
					}
				default:
					more = false
				}
			}
			if events.Send("lines", batch) != nil {
				return
			}
		case <-ping.C:
			if events.Ping() != nil {
				return
			}
		case <-ctx.Done():
			return
		}
	}
}

// Routes adds the HTTP API.
func (s *Services) Routes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/services", web.Handle(func(w http.ResponseWriter, r *http.Request) (any, error) {
		return list(r.Context())
	}))
	mux.HandleFunc("GET /api/services/{name}/logs", s.logs)
	mux.HandleFunc("POST /api/services/{name}/{action}", web.Handle(func(w http.ResponseWriter, r *http.Request) (any, error) {
		return nil, s.act(r)
	}))
}
