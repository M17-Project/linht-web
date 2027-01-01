package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

// These tests run the real program with the simulated services of dev/bin.
// The file manager works on the real files of this computer: tests may only
// write and delete in a folder of t.TempDir().

type server struct {
	t    *testing.T
	cmd  *exec.Cmd
	base string // http://127.0.0.1:port
	fake string // folder of the simulated services
}

type m = map[string]any

var program string

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "linht-web-test")
	if err != nil {
		panic(err)
	}
	program = filepath.Join(dir, "linht-web")
	args := append([]string{"build", "-o", program}, strings.Fields(os.Getenv("BUILD"))...) // BUILD=-race
	if out, err := exec.Command("go", append(args, ".")...).CombinedOutput(); err != nil {
		panic(string(out))
	}
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

func start(t *testing.T, fake string) *server {
	t.Helper()
	if fake == "" {
		fake = t.TempDir()
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	_, port, _ := net.SplitHostPort(l.Addr().String())
	l.Close()
	s := &server{t: t, base: "http://127.0.0.1:" + port, fake: fake}
	s.cmd = exec.Command("dev/run.sh", port)
	s.cmd.Env = append(os.Environ(), "LINHT_FAKE="+fake, "LINHT_WEB="+program, "LINHT_FAKE_STEP=0.2", "HOME="+t.TempDir())
	log, err := os.Create(filepath.Join(t.TempDir(), "log"))
	if err != nil {
		t.Fatal(err)
	}
	s.cmd.Stderr = log
	if err := s.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		s.stop(syscall.SIGTERM)
		log.Close()
		if t.Failed() {
			t.Log("the log is", read(log.Name()))
		} else if strings.Contains(read(log.Name()), "DATA RACE") {
			t.Error(read(log.Name()))
		}
	})
	eventually(t, "the server answers", func() bool {
		r, err := http.Get(s.base + "/api/clock")
		if err == nil {
			r.Body.Close()
		}
		return err == nil
	})
	return s
}

func read(name string) string {
	data, _ := os.ReadFile(name)
	return string(data)
}

func (s *server) stop(sig os.Signal) {
	if s.cmd.ProcessState == nil {
		s.cmd.Process.Signal(sig)
		s.cmd.Wait()
	}
}

// do sends a request as the page does, and returns the status and the answer.
func (s *server) do(method, path string, body any, headers ...string) (int, m) {
	s.t.Helper()
	var r io.Reader
	switch b := body.(type) {
	case nil:
	case string:
		r = strings.NewReader(b)
	default:
		data, _ := json.Marshal(b)
		r = bytes.NewReader(data)
	}
	req, err := http.NewRequest(method, s.base+path, r)
	if err != nil {
		s.t.Fatal(err)
	}
	req.Header.Set("Origin", s.base)
	for i := 0; i < len(headers); i += 2 {
		if headers[i] == "Host" {
			req.Host = headers[i+1]
		} else if headers[i+1] == "" {
			req.Header.Del(headers[i])
		} else {
			req.Header.Set(headers[i], headers[i+1])
		}
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		s.t.Fatal(err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	answer := m{}
	if json.Unmarshal(data, &answer) != nil {
		answer["body"] = string(data)
	}
	return resp.StatusCode, answer
}

func (s *server) want(code int, method, path string, body any, headers ...string) m {
	s.t.Helper()
	got, answer := s.do(method, path, body, headers...)
	if got != code {
		s.t.Fatalf("%s %s: status %d, want %d: %v", method, path, got, code, answer)
	}
	return answer
}

func (s *server) unit(name string) string {
	data, _ := os.ReadFile(filepath.Join(s.fake, "units", "linht-"+name+".service", "active"))
	return strings.TrimSpace(string(data))
}

func (s *server) calls() string {
	data, _ := os.ReadFile(filepath.Join(s.fake, "calls"))
	return string(data)
}

func (s *server) dial(path string) *websocket.Conn {
	s.t.Helper()
	c, _, err := websocket.Dial(context.Background(), "ws"+s.base[4:]+path,
		&websocket.DialOptions{HTTPHeader: http.Header{"Origin": {s.base}}})
	if err != nil {
		s.t.Fatal(err)
	}
	c.SetReadLimit(1 << 20)
	return c
}

func eventually(t *testing.T, what string, f func() bool) {
	t.Helper()
	for i := 0; i < 150; i++ {
		if f() {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal("did not happen: " + what)
}

func TestOtherSitesAreKeptOut(t *testing.T) {
	t.Parallel()
	s := start(t, "")
	evil := "http://evil.example"
	s.want(200, "GET", "/api/status", nil)
	s.want(200, "GET", "/api/status", nil, "Origin", "")
	s.want(403, "GET", "/api/status", nil, "Origin", evil)
	s.want(403, "GET", "/api/status", nil, "Host", "evil.example", "Origin", evil) // DNS rebinding
	s.want(403, "GET", "/", nil, "Host", "evil.example", "Origin", "")
	for _, origin := range []string{evil, "", "null"} {
		s.want(403, "POST", "/api/services/linht-menu.service/stop", nil, "Origin", origin)
	}
	file := filepath.Join(t.TempDir(), "x")
	s.want(403, "PUT", "/api/files/content?path="+file, "x", "Origin", evil)
	if _, err := os.Stat(file); err == nil {
		t.Error("the file was written")
	}
	host, _ := os.Hostname()
	s.want(200, "GET", "/api/status", nil, "Host", host+".local:8080", "Origin", "")
	for _, path := range []string{"/api/terminal", "/api/radio/session"} {
		for _, origin := range []string{evil, "null", ""} {
			h := http.Header{}
			if origin != "" {
				h.Set("Origin", origin)
			}
			if _, _, err := websocket.Dial(context.Background(), "ws"+s.base[4:]+path, &websocket.DialOptions{HTTPHeader: h}); err == nil {
				t.Errorf("%s is open for %q", path, origin)
			}
		}
	}
	if s.unit("menu") != "active" {
		t.Error("the menu was stopped")
	}
	s.want(404, "GET", "/api/images/abc/export", nil) // crashed version 1
	s.want(404, "GET", "/css/", nil)
	s.want(200, "GET", "/", nil)
}

func TestTerminal(t *testing.T) {
	t.Parallel()
	s := start(t, "")
	c := s.dial("/api/terminal")
	defer func() { c.CloseNow() }()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	var all bytes.Buffer
	until := func(text string) {
		t.Helper()
		for !strings.Contains(all.String(), text) {
			_, data, err := c.Read(ctx)
			if err != nil {
				t.Fatalf("no %q: %v in %q", text, err, all.String())
			}
			all.Write(data)
		}
		_, rest, _ := strings.Cut(all.String(), text) // may have the next answer
		all.Reset()
		all.WriteString(rest)
	}
	typed := func(text string) { c.Write(ctx, websocket.MessageBinary, append([]byte{0}, text...)) }
	shown := func(n int) {
		c.Write(ctx, websocket.MessageBinary, binary.BigEndian.AppendUint32([]byte{2}, uint32(n)))
	}
	c.Write(ctx, websocket.MessageBinary, []byte{1, 0, 101, 0, 33})
	typed("stty size; echo $TERM-ok\r")
	until("33 101")
	until("xterm-256color-ok")
	typed("printf 'a\\342\\202\\254b%s\\n' end\r") // UTF-8 comes as it is
	until("a€bend")

	// Without an answer of the page the output stops after half a megabyte.
	// With answers all of it comes.
	typed("head -c 2000000 /dev/zero | tr '\\0' x; echo; echo do''ne\r")
	output := make(chan []byte, 1000)
	go func() {
		defer close(output)
		for {
			_, data, err := c.Read(ctx)
			if err != nil {
				return
			}
			output <- data
		}
	}()
	got := 0
	for quiet := false; !quiet; {
		select {
		case data := <-output:
			got += len(data)
		case <-time.After(700 * time.Millisecond):
			quiet = true
		}
	}
	if got < 500<<10 || got > 600<<10 {
		t.Errorf("%d bytes came without an answer", got)
	}
	shown(got)
	for last := ""; !strings.Contains(last, "done\r\n"); {
		data, ok := <-output
		if !ok {
			t.Fatalf("the output ends after %d bytes with %q", got, last)
		}
		got += len(data)
		shown(len(data))
		last = last[max(0, len(last)-10):] + string(data) // the end may come in two parts
	}
	if got < 2000000 {
		t.Errorf("only %d bytes came", got)
	}
	c.CloseNow()

	// The page is gone: so is what runs in the shell.
	children := func() string {
		out, _ := exec.Command("pgrep", "-P", strconv.Itoa(s.cmd.Process.Pid)).Output()
		return strings.TrimSpace(string(out))
	}
	eventually(t, "the first shell ends", func() bool { return children() == "" })
	c = s.dial("/api/terminal")
	typed("sleep 600\r")
	var shell string
	eventually(t, "sleep runs", func() bool {
		shell = children()
		return shell != "" && exec.Command("pgrep", "-P", shell, "sleep").Run() == nil
	})
	out, _ := exec.Command("pgrep", "-P", shell, "sleep").Output()
	sleep := strings.TrimSpace(string(out))
	c.CloseNow()
	eventually(t, "both end", func() bool {
		_, err := os.Stat("/proc/" + sleep)
		return err != nil && children() == ""
	})

	// The end of the shell ends the connection, also if something still runs.
	c = s.dial("/api/terminal")
	typed("setsid sleep 3 & sleep 0.2; exit\r")
	for {
		kind, data, err := c.Read(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if kind == websocket.MessageText {
			if string(data) != "exit" {
				t.Errorf("the end is %q", data)
			}
			break
		}
	}
	if err := c.Close(websocket.StatusNormalClosure, ""); err != nil {
		t.Error(err)
	}
}

func TestFiles(t *testing.T) {
	t.Parallel()
	s := start(t, "")
	dir := t.TempDir()
	q := func(name string) string { return "?path=" + url.QueryEscape(filepath.Join(dir, name)) }
	odd := "it's a <b>\"file\"<|b> ä%2F&?.txt"
	s.want(200, "PUT", "/api/files/content"+q(odd), "one")
	s.want(409, "PUT", "/api/files/content"+q(odd), "two")
	if a := s.want(200, "GET", "/api/files/content"+q(odd), nil); a["body"] != "one" {
		t.Errorf("content is %v", a)
	}
	s.want(200, "PUT", "/api/files/content"+q(odd)+"&overwrite=1", "two")
	if data, _ := os.ReadFile(filepath.Join(dir, odd)); string(data) != "two" {
		t.Errorf("content is %q", data)
	}
	s.want(200, "POST", "/api/files/folder", m{"path": dir + "/sub"})
	s.want(409, "POST", "/api/files/folder", m{"path": dir + "/sub"})
	s.want(409, "POST", "/api/files/rename", m{"from": dir + "/" + odd, "to": dir + "/sub"})
	s.want(200, "POST", "/api/files/rename", m{"from": dir + "/" + odd, "to": dir + "/sub/x"})
	s.want(409, "DELETE", "/api/files"+q("sub"), nil)
	os.Symlink("sub", dir+"/link")
	syscall.Mkfifo(dir+"/pipe", 0o600)
	s.want(400, "GET", "/api/files/content"+q("pipe"), nil)
	s.want(400, "GET", "/api/files/content"+q("sub"), nil)
	list := s.want(200, "GET", "/api/files"+q(""), nil)["entries"].([]any)
	if len(list) != 3 || list[0].(m)["name"] != "link" || list[0].(m)["dir"] != true {
		t.Errorf("list is %v", list)
	}
	s.want(200, "DELETE", "/api/files"+q("link"), nil) // the link, not the folder
	if _, err := os.Stat(dir + "/sub/x"); err != nil {
		t.Error(err)
	}
	s.want(200, "DELETE", "/api/files"+q("sub")+"&recursive=1", nil)
	s.want(404, "GET", "/api/files"+q("sub"), nil)
	s.want(404, "DELETE", "/api/files"+q("sub"), nil)
	s.want(400, "GET", "/api/files?path=etc", nil)
	if a := s.want(200, "GET", "/api/files/content?path=/proc/version", nil); !strings.HasPrefix(a["body"].(string), "Linux") {
		t.Errorf("/proc/version is %v", a)
	}

	// an upload that breaks off leaves nothing and keeps what was there
	s.want(200, "PUT", "/api/files/content"+q("keep"), "old")
	c, err := net.Dial("tcp", s.base[7:])
	if err != nil {
		t.Fatal(err)
	}
	io.WriteString(c, "PUT /api/files/content"+q("keep")+"&overwrite=1 HTTP/1.1\r\nHost: "+s.base[7:]+
		"\r\nOrigin: "+s.base+"\r\nContent-Length: 1000\r\n\r\nnew")
	parts := func() int { list, _ := filepath.Glob(dir + "/.upload-*"); return len(list) }
	eventually(t, "the upload starts", func() bool { return parts() == 1 })
	c.Close()
	eventually(t, "the part is removed", func() bool { return parts() == 0 })
	if data, _ := os.ReadFile(dir + "/keep"); string(data) != "old" {
		t.Errorf("content is %q", data)
	}
}

func TestServices(t *testing.T) {
	t.Parallel()
	s := start(t, "")
	resp, err := http.Get(s.base + "/api/services")
	if err != nil {
		t.Fatal(err)
	}
	var list []struct {
		Name, Active, Enabled, Description string
		Since                              int64
		Memory                             uint64
	}
	json.NewDecoder(resp.Body).Decode(&list)
	resp.Body.Close()
	if len(list) != 12 || list[7].Name != "linht-menu.service" || list[7].Active != "active" || list[7].Since == 0 || list[7].Memory == 0 {
		t.Fatalf("list is %+v", list)
	}
	s.want(200, "POST", "/api/services/linht-gnssd.service/restart", nil)
	s.want(200, "POST", "/api/services/linht-gnssd.service/disable", nil)
	s.want(400, "POST", "/api/services/sshd.service/stop", nil)
	s.want(400, "POST", "/api/services/linht-menu.service/kill", nil)
	s.want(400, "POST", "/api/services/--root=x/stop", nil)
	if s.unit("gnssd") != "active" {
		t.Error("gnssd is not active")
	}

	// journalctl ends with the page
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", s.base+"/api/services/linht-menu.service/logs?lines=5", nil)
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 64<<10)
	text := ""
	for !strings.Contains(text, `still \u003cb`) {
		n, err := resp.Body.Read(buf)
		if err != nil {
			t.Fatal(err)
		}
		text += string(buf[:n])
	}
	if !strings.Contains(text, "line 5") || strings.Contains(text, "line 6") || strings.Contains(text, "earlier boot") || !strings.Contains(text, "Not UTF-8: \uFFFD!") {
		t.Errorf("log is %q", text)
	}
	children := func() bool { return exec.Command("pgrep", "-P", strconv.Itoa(s.cmd.Process.Pid)).Run() == nil }
	if !children() {
		t.Error("journalctl does not run")
	}
	cancel()
	eventually(t, "journalctl ends", func() bool { return !children() })
}

func TestUpdate(t *testing.T) {
	t.Parallel()
	s := start(t, "")
	st := s.want(200, "GET", "/api/update", nil)
	if st["slot"] != "B" || st["archive"] != nil || st["state"] != "" {
		t.Fatalf("status is %v", st)
	}
	s.want(400, "POST", "/api/update/install", nil)
	s.want(400, "PUT", "/api/update/file/notes.txt", "x")
	s.want(400, "PUT", "/api/update/file/..%2Fx.tar.gz", "x")
	s.want(400, "PUT", "/api/update/file/x.tar.gz", "")
	s.want(200, "PUT", "/api/update/file/one.tar.gz", "11")
	s.want(200, "PUT", "/api/update/file/two%20%28b%29.wic.zst", "222")
	if a := s.want(200, "GET", "/api/update", nil)["archive"].(m); a["name"] != "two (b).wic.zst" || a["size"] != 3.0 {
		t.Fatalf("archive is %v", a)
	}
	if items, _ := os.ReadDir(s.fake + "/update"); len(items) != 1 {
		t.Errorf("folder has %v", items)
	}
	s.want(200, "POST", "/api/update/install", nil)
	s.want(409, "POST", "/api/update/install", nil)
	s.want(409, "DELETE", "/api/update/file", nil)
	c := s.dial("/api/radio/session")
	defer c.CloseNow()
	if a := next(t, c, "refused"); !strings.Contains(a["error"].(string), "update") {
		t.Errorf("answer is %v", a)
	}
	eventually(t, "the update is done", func() bool { return s.want(200, "GET", "/api/update", nil)["state"] == "done" })
	if log := s.want(200, "GET", "/api/update", nil)["log"].(string); !strings.Contains(log, "Writing slot A") {
		t.Errorf("log is %q", log)
	}
	// one that died
	os.WriteFile(s.fake+"/update/status", []byte("running Writing slot A\n"), 0o644)
	if st := s.want(200, "GET", "/api/update", nil); st["state"] != "failed" {
		t.Errorf("status is %v", st)
	}
	s.want(200, "DELETE", "/api/update/file", nil)
	s.want(404, "DELETE", "/api/update/file", nil)
}

// next reads messages of a session up to one of this type.
func next(t *testing.T, c *websocket.Conn, kind string) m {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	for {
		a := m{}
		if err := wsjson.Read(ctx, c, &a); err != nil {
			t.Fatalf("no %q: %v", kind, err)
		}
		if a["type"] == kind {
			return a
		}
	}
}

func TestRadio(t *testing.T) {
	t.Parallel()
	s := start(t, "")
	near := func(got any, want float64) bool { return got.(float64)-want < 31 && want-got.(float64) < 31 }
	st := s.want(200, "GET", "/api/radio", nil)
	chip := st["chip"].(m)
	if st["held"] != false || st["switch"] != "" || chip["mode"] != "rx" || !near(chip["freq_rx"], 433475000) {
		t.Fatalf("state is %v", st)
	}
	if strings.Contains(s.calls(), "tx-off") || strings.Contains(s.calls(), " stop") {
		t.Fatal("looking has changed something")
	}

	// Doom starts the menu again when it ends
	os.WriteFile(s.fake+"/units/linht-doom.service/active", []byte("active\n"), 0o644)
	os.WriteFile(s.fake+"/units/linht-menu.service/active", []byte("inactive\n"), 0o644)
	c := s.dial("/api/radio/session")
	defer func() { c.CloseNow() }()
	next(t, c, "held")
	for _, u := range []string{"menu", "doom", "zmq-proxy"} {
		if s.unit(u) != "inactive" {
			t.Errorf("%s still runs", u)
		}
	}
	other := s.dial("/api/radio/session")
	defer other.CloseNow()
	if a := next(t, other, "refused"); !strings.Contains(a["error"].(string), "another page") {
		t.Errorf("answer is %v", a)
	}
	s.want(409, "POST", "/api/services/linht-menu.service/start", nil)
	s.want(409, "POST", "/api/settings/apply", nil)
	s.want(409, "POST", "/api/update/install", nil)

	id := 0
	run := func(cmd m) m {
		t.Helper()
		id++
		cmd["id"] = id
		if err := wsjson.Write(context.Background(), c, cmd); err != nil {
			t.Fatal(err)
		}
		a := next(t, c, "reply")
		if a["id"] != float64(id) {
			t.Fatalf("answer is %v", a)
		}
		return a
	}
	ok := func(cmd m) m {
		t.Helper()
		a := run(cmd)
		if a["error"] != nil {
			t.Fatalf("%v: %v", cmd, a["error"])
		}
		return a["state"].(m)
	}
	if c := ok(m{"cmd": "freq", "name": "rx", "value": 438512500})["chip"].(m); !near(c["freq_rx"], 438512500) {
		t.Errorf("chip is %v", c)
	}
	if c := ok(m{"cmd": "freq", "name": "tx", "value": 430912500})["chip"].(m); !near(c["freq_tx"], 430912500) || !near(c["freq_rx"], 438512500) {
		t.Errorf("chip is %v", c)
	}
	for name, values := range map[string][]float64{"lna": {48, 42, 36, 24, 12, 0}, "pga": {0, 14, 30}, "dac": {0, -3, -6, -9}, "mixer": {-37.5, -13.5, -7.5}} {
		for _, v := range values {
			if c := ok(m{"cmd": "gain", "name": name, "value": v})["chip"].(m); c[name] != v {
				t.Errorf("%s is %v, want %v", name, c[name], v)
			}
		}
	}
	if a := ok(m{"cmd": "attenuate", "name": "both", "value": 31.5})["attenuators"].([]any); a[0] != 31.5 || a[1] != 31.5 {
		t.Errorf("attenuators are %v", a)
	}
	if st := ok(m{"cmd": "write", "address": 0x10, "value": 0x0A}); st["chip"].(m)["registers"].([]any)[0x10].(m)["value"] != 10.0 {
		t.Errorf("chip is %v", st)
	}
	ok(m{"cmd": "freq", "name": "rx", "value": 380e6})         // down to 356 MHz (TETRA networks)
	ok(m{"cmd": "freq", "name": "rx", "value": 511_999_969.0}) // up to the top of the register
	for _, bad := range []m{
		{"cmd": "freq", "name": "rx", "value": 355e6}, {"cmd": "freq", "name": "tx", "value": 512e6}, {"cmd": "gain", "name": "lna", "value": 47},
		{"cmd": "gain", "name": "pga", "value": 31}, {"cmd": "gain", "name": "mixer", "value": -8}, {"cmd": "gain", "name": "x", "value": 0},
		{"cmd": "attenuate", "name": "1", "value": 32}, {"cmd": "attenuate", "name": "1", "value": 0.3}, {"cmd": "attenuate", "name": "3", "value": 1},
		{"cmd": "write", "address": 0x07, "value": 1}, {"cmd": "write", "address": 0x14, "value": 1}, {"cmd": "write", "address": 0x10, "value": 256},
		{"cmd": "mode", "name": "x"}, {"cmd": "x"},
	} {
		if run(bad)["error"] == nil {
			t.Errorf("%v was done", bad)
		}
	}

	// all that can transmit asks first
	for _, cmd := range []m{
		{"cmd": "mode", "name": "tx"}, {"cmd": "mode", "name": "tx_full"}, {"cmd": "mode", "name": "full_duplex"},
		{"cmd": "enable", "name": "tx", "on": true}, {"cmd": "enable", "name": "pa", "on": true}, {"cmd": "switch", "on": true},
		{"cmd": "write", "address": 0, "value": 0x0D},
	} {
		if a := run(cmd); a["confirm"] != true || a["state"].(m)["chip"].(m)["tx"] != false || a["state"].(m)["switch"] != "rx" {
			t.Errorf("%v did not ask: %v", cmd, a)
		}
		cmd["confirm"] = true
		if st := ok(cmd); st["chip"].(m)["tx"] != true && st["chip"].(m)["pa"] != true && st["switch"] != "tx" {
			t.Errorf("%v did nothing: %v", cmd, st)
		}
		if st := ok(m{"cmd": "safe"}); st["chip"].(m)["tx"] != false || st["chip"].(m)["pa"] != false || st["switch"] != "rx" {
			t.Errorf("still on after %v: %v", cmd, st)
		}
	}

	// the page goes away while it transmits
	ok(m{"cmd": "mode", "name": "tx_full", "confirm": true})
	ok(m{"cmd": "switch", "on": true, "confirm": true})
	os.Remove(s.fake + "/calls")
	c.CloseNow()
	eventually(t, "the menu is back", func() bool { return s.unit("menu") == "active" && s.unit("zmq-proxy") == "active" })
	st = s.want(200, "GET", "/api/radio", nil)
	if chip = st["chip"].(m); st["held"] != false || chip["tx"] != false || chip["pa"] != false {
		t.Errorf("state is %v", st)
	}
	if !strings.Contains(s.calls(), "linht-tx-off") {
		t.Error("linht-tx-off was not called")
	}
}

// A page that is still connected but does not answer any more.
func TestRadioDeadPage(t *testing.T) {
	t.Parallel()
	s := start(t, "")
	c := s.dial("/api/radio/session")
	defer c.CloseNow()
	next(t, c, "held") // from here on nobody reads, so no ping is answered
	began := time.Now()
	eventually(t, "the menu is back", func() bool { return s.unit("menu") == "active" })
	if took := time.Since(began); took > 12*time.Second {
		t.Errorf("it took %v", took)
	}
}

// The server ends during a takeover, in order or not.
func TestRadioServerEnds(t *testing.T) {
	t.Parallel()
	for _, sig := range []syscall.Signal{syscall.SIGTERM, syscall.SIGKILL} {
		s := start(t, "")
		c := s.dial("/api/radio/session")
		next(t, c, "held")
		s.stop(sig)
		c.CloseNow()
		if sig == syscall.SIGKILL {
			if s.unit("menu") != "inactive" {
				t.Fatal("the menu runs")
			}
			s = start(t, s.fake) // as systemd does
		}
		if s.unit("menu") != "active" || s.unit("zmq-proxy") != "active" {
			t.Errorf("%v: the menu does not run", sig)
		}
		if _, err := os.Stat(s.fake + "/linht-web-radio.json"); err == nil {
			t.Errorf("%v: the note is still there", sig)
		}
	}
}

func TestStopTX(t *testing.T) {
	t.Parallel()
	s := start(t, "")
	s.want(200, "POST", "/api/radio/stop-tx", nil)
	calls := s.calls()
	off, stop, begin := strings.Index(calls, "linht-tx-off"), strings.Index(calls, "systemctl stop"), strings.Index(calls, "systemctl start")
	if off < 0 || stop < off || begin < stop {
		t.Errorf("calls are %q", calls)
	}
	if s.unit("menu") != "active" {
		t.Error("the menu does not run")
	}
}

func TestSettingsAndStatus(t *testing.T) {
	t.Parallel()
	s := start(t, "")
	change := func(path, old, value string) m {
		return m{"changes": []m{{"path": path, "old": old, "value": value}}}
	}
	s.want(200, "PATCH", "/api/settings", change("settings.callsign", "L1NHT", "OE1XYZ"))
	a := s.want(409, "PATCH", "/api/settings", change("settings.callsign", "L1NHT", "OE1ABC"))
	if p := a["data"].([]any)[0].(m); p["path"] != "settings.callsign" || p["value"] != "OE1XYZ" {
		t.Errorf("answer is %v", a)
	}
	s.want(422, "PATCH", "/api/settings", change("settings.fm.squelch", "0", "11"))
	s.want(400, "PATCH", "/api/settings", "{")
	st := s.want(200, "GET", "/api/status", nil)
	if st["callsign"] != "OE1XYZ" || st["slot"] != "B" || st["battery"].(m)["percent"] != 66.8 {
		t.Errorf("status is %v", st)
	}
	os.Remove(s.fake + "/calls")
	s.want(200, "POST", "/api/settings/apply", nil)
	if !strings.Contains(s.calls(), "try-restart linht-menu.service") {
		t.Errorf("calls are %q", s.calls())
	}
	s.want(200, "POST", "/api/clock", m{"ahead_ms": -1234.5})
	if !strings.Contains(s.calls(), "linht-clock ahead -1.234500") {
		t.Errorf("calls are %q", s.calls())
	}
	s.want(400, "POST", "/api/clock", m{})
}
