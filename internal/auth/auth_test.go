package auth

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

// RFC 7914 section 11, the first 32 bytes
func TestKey(t *testing.T) {
	for _, c := range []struct {
		p, s   string
		rounds int
		want   string
	}{
		{"passwd", "salt", 1, "55ac046e56e3089fec1691c22544b605f94185216dde0465e68b9d57c20dacbc"},
		{"Password", "NaCl", 80000, "4ddcd8f60b98be21830cee5ef22701f9641a4418d04c0414aeff08876b34ab56"},
	} {
		if got := hex.EncodeToString(Key(c.p, c.s, c.rounds)); got != c.want {
			t.Errorf("Key(%q, %q, %d) = %s, want %s", c.p, c.s, c.rounds, got, c.want)
		}
	}
	if hex.EncodeToString(Key("abcd-efgh jkmn", "x", 3)) != hex.EncodeToString(Key("abcdefghjkmn", "x", 3)) {
		t.Error("spaces and dashes must not count")
	}
}

func TestGenerate(t *testing.T) {
	seen := map[string]bool{}
	for i := 0; i < 50; i++ {
		p, err := Generate()
		if err != nil || len(p) != 14 || p[4] != '-' || p[9] != '-' || Check(p) != nil {
			t.Fatalf("Generate() = %q, %v", p, err)
		}
		for _, c := range Normal(p) {
			if !strings.ContainsRune(alphabet, c) {
				t.Fatalf("%q has %c", p, c)
			}
		}
		seen[p] = true
	}
	if len(seen) != 50 {
		t.Error("the same password twice")
	}
}

func TestCheck(t *testing.T) {
	for p, ok := range map[string]bool{"short": false, "a-b-c-d-e-f-g": false, "longenough": true,
		strings.Repeat("x", MaxLen+1): false, "za\u017c\u00f3\u0142\u0107 g\u0119\u015bl\u0105": false, "abc defgh": true} {
		if (Check(p) == nil) != ok {
			t.Errorf("Check(%q) = %v", p, Check(p))
		}
	}
}

type tester struct {
	t   *testing.T
	a   *Auth
	h   http.Handler
	now time.Time
}

func newTester(t *testing.T) *tester {
	ts := &tester{t: t, now: time.Unix(1_800_000_000, 0)}
	ts.a = &Auth{File: filepath.Join(t.TempDir(), "sub", "web-password"), Salt: "linht-test", OpenOn: "usb0",
		Now:   func() time.Time { return ts.now },
		Addrs: func(string) ([]net.IP, error) { return []net.IP{net.ParseIP("10.17.17.17")}, nil }}
	if err := ts.a.Load(); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	ts.a.Routes(mux)
	mux.HandleFunc("GET /api/secret", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("ok")) })
	mux.HandleFunc("POST /api/secret", func(w http.ResponseWriter, r *http.Request) { // the body still there
		b, _ := io.ReadAll(r.Body)
		w.Write(append([]byte("ok "), b...))
	})
	mux.HandleFunc("PUT /api/upload", func(w http.ResponseWriter, r *http.Request) {
		if b, err := io.ReadAll(r.Body); err != nil {
			http.Error(w, err.Error(), 400)
		} else {
			w.Write(b)
		}
	})
	mux.HandleFunc("GET /api/nothing", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Test", "yes")
		w.WriteHeader(204)
	})
	mux.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("page")) })
	ts.h = ts.a.Wrap(mux)
	return ts
}

// do sends a request that came in at the local address local
func (ts *tester) do(method, path, local, body string) *httptest.ResponseRecorder {
	return ts.doH(method, path, local, body, "")
}

func (ts *tester) doH(method, path, local, body, sig string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	addr := &net.TCPAddr{IP: net.ParseIP(local), Port: 80}
	r = r.WithContext(context.WithValue(r.Context(), http.LocalAddrContextKey, addr))
	if sig != "" {
		r.Header.Set(Header, sig)
	}
	w := httptest.NewRecorder()
	ts.h.ServeHTTP(w, r)
	return w
}

func decode(t *testing.T, w *httptest.ResponseRecorder) map[string]any {
	var v map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil {
		t.Fatalf("%d %q: %v", w.Code, w.Body.String(), err)
	}
	return v
}

const usb, fart = "10.17.17.17", "10.73.116.71"

// client is a session as web/js/session.js keeps it
type client struct {
	id  string
	key []byte
	n   int
}

// login does what login.js does
func (ts *tester) login(password string) (*httptest.ResponseRecorder, *client) {
	c := decode(ts.t, ts.do("POST", "/api/auth/challenge", fart, ""))
	key := Key(password, c["salt"].(string), int(c["rounds"].(float64)))
	nonce := c["nonce"].(string)
	body, _ := json.Marshal(map[string]string{"nonce": nonce, "proof": Proof(key, nonce)})
	w := ts.do("POST", "/api/auth/login", fart, string(body))
	if w.Code != 200 {
		return w, nil
	}
	v := decode(ts.t, w)
	return w, &client{id: v["session"].(string), key: SessionKey(key, nonce)}
}

// sig signs a request made at the time ms
func (c *client) sig(method, target, body string, ms int64) string {
	c.n++
	rnd := fmt.Sprintf("%08x", c.n)
	sum := sha256.Sum256([]byte(body))
	b := "b" + hex.EncodeToString(sum[:])
	t := fmt.Sprint(ms)
	return strings.Join([]string{c.id, t, rnd, b, Sign(c.key, method, target, t, rnd, b)}, ".")
}

// read sends a signed request and checks its signed answer
func (ts *tester) read(c *client, method, path, body string) (int, string) {
	ts.t.Helper()
	sig := c.sig(method, path, body, ts.now.UnixMilli())
	w := ts.doH(method, path, fart, body, sig)
	st, _, data, err := unframe(c.key, sig[strings.LastIndex(sig, ".")+1:], w.Result())
	if err != nil {
		ts.t.Fatalf("%s %s: %v", method, path, err)
	}
	return st, string(data)
}

// unframe reads the records of a signed answer, as readSigned() in
// web/js/session.js
func unframe(key []byte, tag string, r *http.Response) (int, map[string]string, []byte, error) {
	if r.StatusCode != 200 || r.Header.Get(FramedHeader) != "1" {
		return 0, nil, nil, fmt.Errorf("not framed: %d", r.StatusCode)
	}
	b, _ := io.ReadAll(r.Body)
	var head struct {
		Status int               `json:"status"`
		Header map[string]string `json:"header"`
	}
	var out []byte
	for n := uint64(0); ; n++ {
		if len(b) < 5 {
			return 0, nil, nil, fmt.Errorf("record %d: cut short", n)
		}
		kind, l := b[0], int(binary.BigEndian.Uint32(b[1:5]))
		if len(b) < 5+l+32 {
			return 0, nil, nil, fmt.Errorf("record %d: cut short", n)
		}
		data, mac := b[5:5+l], b[5+l:5+l+32]
		if !hmac.Equal(mac, RecordMAC(key, tag, n, kind, data)) {
			return 0, nil, nil, fmt.Errorf("record %d: wrong MAC", n)
		}
		b = b[5+l+32:]
		switch {
		case n == 0 && kind == 'h':
			json.Unmarshal(data, &head)
		case n > 0 && kind == 'd':
			out = append(out, data...)
		case n > 0 && kind == 'e':
			if len(b) != 0 {
				return 0, nil, nil, fmt.Errorf("more after the end")
			}
			return head.Status, head.Header, out, nil
		default:
			return 0, nil, nil, fmt.Errorf("record %d: kind %c", n, kind)
		}
	}
}

// signed sends a request with the header
func (ts *tester) signed(c *client, method, path, body string) *httptest.ResponseRecorder {
	return ts.doH(method, path, fart, body, c.sig(method, path, body, ts.now.UnixMilli()))
}

func TestOpenOverUSB(t *testing.T) {
	ts := newTester(t)
	for _, local := range []string{usb, "127.0.0.1", "::1"} {
		if w := ts.do("GET", "/api/secret", local, ""); w.Code != 200 {
			t.Errorf("%s: %d", local, w.Code)
		}
	}
	if w := ts.do("GET", "/api/secret", fart, ""); w.Code != 401 {
		t.Errorf("over FART without login: %d", w.Code)
	}
	if w := ts.do("GET", "/", fart, ""); w.Code != 200 {
		t.Errorf("the page over FART: %d", w.Code)
	}
	if w := ts.do("GET", "/js/login.js", fart, ""); w.Code != 200 {
		t.Errorf("the files of the page over FART: %d", w.Code)
	}
	if v := decode(t, ts.do("GET", "/api/auth", fart, "")); v["open"] != false || v["in"] != false {
		t.Errorf("/api/auth over FART: %v", v)
	}
	if w := ts.do("GET", "/api/auth/password", fart, ""); w.Code != 403 {
		t.Errorf("the password shown over FART: %d", w.Code)
	}
}

func TestLogin(t *testing.T) {
	ts := newTester(t)
	data, err := os.ReadFile(ts.a.File)
	if err != nil {
		t.Fatal(err)
	}
	if st, _ := os.Stat(ts.a.File); st.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", st.Mode())
	}
	password := strings.TrimSpace(string(data))
	if v := decode(t, ts.do("GET", "/api/auth/password", usb, "")); v["password"] != password {
		t.Errorf("shown over USB: %v, file %q", v, password)
	}

	w, c := ts.login(password)
	if w.Code != 200 {
		t.Fatalf("login: %d %s", w.Code, w.Body)
	}
	if len(w.Result().Cookies()) != 0 {
		t.Error("a cookie")
	}
	if st, body := ts.read(c, "GET", "/api/secret", ""); st != 200 || body != "ok" {
		t.Errorf("signed: %d %q", st, body)
	}
	if w := ts.signed(c, "GET", "/api/secret?a=1&b=x%20y", ""); w.Code != 200 {
		t.Errorf("signed, with a query: %d", w.Code)
	}

	// heard on the air and sent again, or changed
	sig := c.sig("GET", "/api/secret", "", ts.now.UnixMilli())
	ts.doH("GET", "/api/secret", fart, "", sig)
	if w := ts.doH("GET", "/api/secret", fart, "", sig); w.Code != 400 || w.Header().Get(FramedHeader) != "" {
		t.Errorf("the same signature again (refused, but the session goes on): %d", w.Code)
	}
	if w := ts.doH("GET", "/api/other", fart, "", c.sig("GET", "/api/secret", "", ts.now.UnixMilli())); w.Code != 401 {
		t.Errorf("another path: %d", w.Code)
	}
	if w := ts.doH("POST", "/api/secret", fart, `{"b":2}`, c.sig("POST", "/api/secret", `{"b":1}`, ts.now.UnixMilli())); w.Code != 401 {
		t.Errorf("another body: %d", w.Code)
	}
	if st, body := ts.read(c, "POST", "/api/secret", `{"b":1}`); st != 200 || body != `ok {"b":1}` {
		t.Errorf("a signed body: %d %q", st, body)
	}
	if w := ts.doH("GET", "/api/secret", fart, "", c.sig("GET", "/api/secret", "", ts.now.Add(-2*window).UnixMilli())); w.Code != 401 {
		t.Errorf("too old: %d", w.Code)
	}
	other := &client{id: c.id, key: []byte("not the key")}
	if w := ts.signed(other, "GET", "/api/secret", ""); w.Code != 401 {
		t.Errorf("without the session key: %d", w.Code)
	}
	if w := ts.doH("PUT", "/api/secret", fart, "file", strings.Replace(c.sig("PUT", "/api/secret", "file", ts.now.UnixMilli()), ".b", ".n", 1)); w.Code != 401 {
		t.Errorf("a body without its hash: %d", w.Code)
	}

	// in the URL, for WebSockets and downloads
	sig = c.sig("GET", "/api/secret?x=1", "", ts.now.UnixMilli())
	if w := ts.do("GET", "/api/secret?x=1&auth="+sig, fart, ""); w.Code != 200 {
		t.Errorf("auth= in the URL: %d", w.Code)
	}
	sig = c.sig("GET", "/api/secret", "", ts.now.UnixMilli())
	if w := ts.do("GET", "/api/secret?auth="+sig, fart, ""); w.Code != 200 {
		t.Errorf("auth= alone: %d", w.Code)
	}

	// typed without the dashes, a nonce used twice
	if w, _ := ts.login(Normal(password)); w.Code != 200 {
		t.Errorf("without the dashes: %d", w.Code)
	}
	ch := decode(t, ts.do("POST", "/api/auth/challenge", fart, ""))
	nonce := ch["nonce"].(string)
	body, _ := json.Marshal(map[string]string{"nonce": nonce, "proof": Proof(Key(password, "linht-test", Rounds), nonce)})
	ts.do("POST", "/api/auth/login", fart, string(body))
	if w := ts.do("POST", "/api/auth/login", fart, string(body)); w.Code != 400 {
		t.Errorf("a nonce used again: %d", w.Code)
	}

	// the session ends when it is not used
	ts.now = ts.now.Add(idle + time.Minute)
	if w := ts.signed(c, "GET", "/api/secret", ""); w.Code != 401 {
		t.Errorf("after %v: %d", idle, w.Code)
	}

	// log out
	_, c = ts.login(password)
	ts.signed(c, "POST", "/api/auth/logout", "")
	if w := ts.signed(c, "GET", "/api/secret", ""); w.Code != 401 {
		t.Errorf("after the logout: %d", w.Code)
	}
}

func TestWrongPasswords(t *testing.T) {
	if testing.Short() {
		t.Skip("waits 1 s per wrong password")
	}
	ts := newTester(t)
	for i := 0; i < maxFails; i++ {
		if w, _ := ts.login("wrong-password"); w.Code != 401 {
			t.Fatalf("try %d: %d", i, w.Code)
		}
	}
	data, _ := os.ReadFile(ts.a.File)
	if w, _ := ts.login(strings.TrimSpace(string(data))); w.Code != 429 {
		t.Errorf("the right one after %d wrong ones: %d", maxFails, w.Code)
	}
	ts.now = ts.now.Add(time.Minute + time.Second)
	if w, _ := ts.login(strings.TrimSpace(string(data))); w.Code != 200 {
		t.Errorf("a minute later: %d", w.Code)
	}
}

func TestSetPassword(t *testing.T) {
	ts := newTester(t)
	old, _ := os.ReadFile(ts.a.File)
	_, c := ts.login(strings.TrimSpace(string(old)))

	if w := ts.signed(c, "PUT", "/api/auth/password", `{"password":"over-the-air"}`); w.Code != 403 {
		t.Errorf("changed over FART: %d", w.Code)
	}
	if w := ts.do("PUT", "/api/auth/password", usb, `{"password":"short"}`); w.Code != 400 {
		t.Errorf("too short: %d", w.Code)
	}
	if v := decode(t, ts.do("PUT", "/api/auth/password", usb, `{"password":"my own one"}`)); v["password"] != "my own one" {
		t.Errorf("set: %v", v)
	}
	if w := ts.signed(c, "GET", "/api/secret", ""); w.Code != 401 {
		t.Errorf("the old session after the change: %d", w.Code)
	}
	if w, _ := ts.login("myownone"); w.Code != 200 {
		t.Errorf("the new one: %d", w.Code)
	}
	v := decode(t, ts.do("PUT", "/api/auth/password", usb, `{"password":""}`))
	if p, _ := v["password"].(string); Check(p) != nil || len(p) != 14 {
		t.Errorf("a new one made: %v", v)
	}

	// changed by hand in the file
	os.WriteFile(ts.a.File, []byte("by-hand-123\n"), 0o600)
	future := time.Now().Add(time.Hour)
	os.Chtimes(ts.a.File, future, future)
	if w, _ := ts.login("by-hand-123"); w.Code != 200 {
		t.Errorf("after a change of the file: %d", w.Code)
	}
}

func TestFramed(t *testing.T) {
	ts := newTester(t)
	data, _ := os.ReadFile(ts.a.File)
	_, c := ts.login(strings.TrimSpace(string(data)))

	// a status without a body, its header
	sig := c.sig("GET", "/api/nothing", "", ts.now.UnixMilli())
	tag := sig[strings.LastIndex(sig, ".")+1:]
	st, head, body, err := unframe(c.key, tag, ts.doH("GET", "/api/nothing", fart, "", sig).Result())
	if err != nil || st != 204 || head["X-Test"] != "yes" || len(body) != 0 {
		t.Errorf("204: %d %v %q %v", st, head, body, err)
	}

	// changed, cut short, or bound to another request
	sig = c.sig("GET", "/api/secret", "", ts.now.UnixMilli())
	tag = sig[strings.LastIndex(sig, ".")+1:]
	w := ts.doH("GET", "/api/secret", fart, "", sig)
	raw := w.Body.Bytes()
	for name, b := range map[string][]byte{
		"changed":    bytes.Replace(bytes.Clone(raw), []byte("ok"), []byte("no"), 1),
		"cut short":  raw[:len(raw)-37],
		"no records": nil,
	} {
		r := w.Result()
		r.Body = io.NopCloser(bytes.NewReader(b))
		if _, _, _, err := unframe(c.key, tag, r); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	r := w.Result()
	r.Body = io.NopCloser(bytes.NewReader(raw))
	if _, _, _, err := unframe(c.key, "another request", r); err == nil {
		t.Error("the answer of another request: no error")
	}
}

func TestUploadChecked(t *testing.T) {
	ts := newTester(t)
	data, _ := os.ReadFile(ts.a.File)
	_, c := ts.login(strings.TrimSpace(string(data)))
	upload := func(signedBody, sent string) (int, string) {
		sig := c.sig("PUT", "/api/upload", signedBody, ts.now.UnixMilli())
		r := httptest.NewRequest("PUT", "/api/upload", strings.NewReader(sent))
		r = r.WithContext(context.WithValue(r.Context(), http.LocalAddrContextKey, &net.TCPAddr{IP: net.ParseIP(fart), Port: 80}))
		r.Header.Set(Header, sig)
		r.Header.Set("Content-Type", "application/octet-stream")
		w := httptest.NewRecorder()
		ts.h.ServeHTTP(w, r)
		st, _, body, err := unframe(c.key, sig[strings.LastIndex(sig, ".")+1:], w.Result())
		if err != nil {
			t.Fatal(err)
		}
		return st, string(body)
	}
	big := strings.Repeat("0123456789", 300000) // 3 MB, more than the buffered bodies
	if st, body := upload(big, big); st != 200 || body != big {
		t.Errorf("the signed file: %d, %d bytes", st, len(body))
	}
	if st, body := upload(big, big[:len(big)-1]+"X"); st != 400 || !strings.Contains(body, "not the signed one") {
		t.Errorf("a changed file: %d %q", st, body)
	}
}

func TestSocket(t *testing.T) {
	ts := newTester(t)
	data, _ := os.ReadFile(ts.a.File)
	_, c := ts.login(strings.TrimSpace(string(data)))
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/echo", func(w http.ResponseWriter, r *http.Request) {
		conn, err := Accept(w, r)
		if err != nil {
			return
		}
		defer conn.CloseNow()
		for {
			typ, msg, err := conn.Read(r.Context())
			if err != nil {
				return
			}
			conn.Write(r.Context(), typ, append([]byte("echo "), msg...))
		}
	})
	srv := httptest.NewServer(ts.a.Wrap(mux))
	defer srv.Close()
	ts.a.OpenOn = "" // a login also on 127.0.0.1
	ts.now = time.Now()
	c.n = 1000

	sig := c.sig("GET", "/api/echo", "", ts.now.UnixMilli())
	tag := sig[strings.LastIndex(sig, ".")+1:]
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	ws, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http")+"/api/echo?auth="+sig, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ws.CloseNow()
	send := func(n uint64, typ websocket.MessageType, msg string, macOf string) {
		mac := MessageMAC(c.key, tag, "c", n, typ, []byte(macOf))
		var out []byte
		if typ == websocket.MessageText {
			out = append([]byte(hex.EncodeToString(mac)), msg...)
		} else {
			out = append(mac, msg...)
		}
		ws.Write(ctx, typ, out)
	}
	for n, typ := range []websocket.MessageType{websocket.MessageText, websocket.MessageBinary} {
		send(uint64(n), typ, "hello", "hello")
		rt, got, err := ws.Read(ctx)
		if err != nil {
			t.Fatal(err)
		}
		var mac []byte
		if rt == websocket.MessageText {
			mac, _ = hex.DecodeString(string(got[:64]))
			got = got[64:]
		} else {
			mac, got = got[:32], got[32:]
		}
		if string(got) != "echo hello" || !hmac.Equal(mac, MessageMAC(c.key, tag, "s", uint64(n), rt, got)) {
			t.Errorf("message %d: %q", n, got)
		}
	}
	send(2, websocket.MessageText, "rm -rf /", "ls") // changed on its way
	if _, _, err := ws.Read(ctx); websocket.CloseStatus(err) != websocket.StatusPolicyViolation {
		t.Errorf("a changed message: %v", err)
	}

	// without a signature over a network that is not USB: no socket
	if _, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http")+"/api/echo", nil); err == nil {
		t.Error("a socket without a login")
	}
}
