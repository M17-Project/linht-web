// linht-web shows and controls a LinHT radio in the browser.
package main

import (
	"context"
	"embed"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"linht-web/internal/auth"
	"linht-web/internal/channels"
	"linht-web/internal/contacts"
	"linht-web/internal/files"
	"linht-web/internal/logbook"
	"linht-web/internal/radio"
	"linht-web/internal/ringtones"
	"linht-web/internal/settings"
	"linht-web/internal/system"
	"linht-web/internal/term"
	"linht-web/internal/units"
	"linht-web/internal/update"
	"linht-web/internal/web"
)

//go:embed web
var content embed.FS

func main() {
	listen := flag.String("listen", ":80", "address and port of the web server")
	hosts := flag.String("host", "", "more names the radio may be opened by, separated by commas")
	settingsFile := flag.String("settings", "/usr/share/linht/settings.yaml", "settings of the radio")
	updateDir := flag.String("update-dir", "/home/.linht-update", "folder for system updates")
	dataDir := flag.String("data-dir", "/var/lib/linht", "folder of the channels and contacts")
	logFile := flag.String("log-file", "/home/log/log.db", "the LOG of linht-menu")
	runDir := flag.String("run-dir", "/run", "folder for what is forgotten when the radio restarts")
	shell := flag.String("shell", "/bin/bash", "shell of the terminal")
	dev := flag.String("dev", "", "serve the page from this folder, to work on it")
	fake := flag.Bool("fake-radio", false, "use a simulated radio chip")
	passFile := flag.String("password-file", "/var/lib/linht/web-password", "the password over other networks than USB, made at the first start")
	openOn := flag.String("open-on", "usb0", "the interface that needs no password, as the radio itself, empty for a password everywhere")
	flag.Parse()
	login := &auth.Auth{File: *passFile, Salt: salt(), OpenOn: *openOn}
	if err := run(*listen, *hosts, *settingsFile, *updateDir, *dataDir, *logFile, *runDir, *shell, *dev, *fake, login); err != nil {
		slog.Error("linht-web ends", "error", err)
		os.Exit(1)
	}
}

// salt of the password: the chip serial number of the i.MX93, so the same
// password gives another key in each radio
func salt() string {
	for _, f := range []string{"/sys/devices/soc0/serial_number", "/etc/machine-id"} {
		if b, err := os.ReadFile(f); err == nil && len(strings.TrimSpace(string(b))) > 0 {
			return "linht-web:" + strings.TrimSpace(string(b))
		}
	}
	return "linht-web"
}

func run(listen, hosts, settingsFile, updateDir, dataDir, logFile, runDir, shell, dev string, fake bool, login *auth.Auth) error {
	if err := login.Load(); err != nil {
		return err
	}
	hostname, _ := os.Hostname()
	store := &settings.Store{Path: settingsFile,
		TxCal: []string{dataDir + "/factory/tx_cal.yaml", filepath.Join(filepath.Dir(settingsFile), "tx_cal.yaml")}}
	updater := &update.Updater{Dir: updateDir, Command: "linht-update"}
	rf := &radio.Radio{HW: &radio.Board{}, RunFile: runDir + "/linht-web-radio.json"}
	if fake {
		rf.HW = radio.NewFake()
	}
	rf.Busy = func() string {
		if updater.Running() {
			return "An update is being installed"
		}
		return ""
	}
	updater.Busy = func() string {
		if rf.Held() {
			return "The radio is taken over. Release it in the SX1255 app first"
		}
		return ""
	}
	services := &units.Services{Deny: rf.Deny}
	sys := &system.System{
		Version:  update.Version(),
		Hostname: hostname,
		Callsign: func() string { return store.Get("settings.callsign") },
		Slot:     updater.Slot,
	}

	book := contacts.New(dataDir)
	logbook := logbook.New(logFile)
	logbook.Callsign = func() string { return store.Get("settings.callsign") }
	logbook.Calls = book.Callsigns

	mux := http.NewServeMux()
	tones := &ringtones.Tones{Dir: dataDir + "/ringtones", Store: store}
	for _, add := range []func(*http.ServeMux){login.Routes, store.Routes, tones.Routes, updater.Routes, rf.Routes, services.Routes, sys.Routes,
		channels.New(dataDir + "/channels.db").Routes, book.Routes, logbook.Routes,
		(&term.Terminals{Shell: shell}).Routes, files.Routes} {
		add(mux)
	}
	// linht-menu reads most settings only when it starts
	mux.HandleFunc("POST /api/settings/apply", web.Handle(func(w http.ResponseWriter, r *http.Request) (any, error) {
		if rf.Held() {
			return nil, web.Errorf(http.StatusConflict, "The radio is taken over. Its programs read the settings when you release it")
		}
		return nil, units.Ctl(context.WithoutCancel(r.Context()), "try-restart", "linht-menu.service")
	}))
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		web.Fail(w, r, web.Errorf(http.StatusNotFound, "There is no %s %s", r.Method, r.URL.Path))
	})
	page, err := pageHandler(dev)
	if err != nil {
		return err
	}
	mux.Handle("/", page)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	server := &http.Server{
		Handler:           web.NewGuard(hostname, strings.Split(hosts, ",")...).Wrap(login.Wrap(mux)),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       2 * time.Minute,
		BaseContext:       func(net.Listener) context.Context { return ctx },
	}
	listener, err := net.Listen("tcp", listen)
	if err != nil {
		return err
	}
	rf.Recover()
	slog.Info("linht-web runs", "address", listener.Addr().String(), "system", sys.Version)

	failed := make(chan error, 1)
	go func() { failed <- server.Serve(listener) }()
	select {
	case err := <-failed:
		rf.Close()
		return fmt.Errorf("the web server stopped: %w", err)
	case <-ctx.Done():
	}
	rf.Close() // before anything else: switches the transmitter off
	sctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := server.Shutdown(sctx); err != nil && !errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	return nil
}

func pageHandler(dev string) (http.Handler, error) {
	if dev != "" {
		files := http.FileServer(http.Dir(dev))
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "no-store")
			files.ServeHTTP(w, r)
		}), nil
	}
	root, err := fs.Sub(content, "web")
	if err != nil {
		return nil, err
	}
	return web.Static(root)
}
