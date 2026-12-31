// Package auth asks for the password of the radio on all networks but USB.
//
// The USB network goes to the computer of the owner only, so it needs no
// login, as before. On all other networks (FART, a Wi-Fi) the page asks for
// the password. These may be radio links, where everybody can listen and
// nothing may be encrypted, so the password itself is never sent:
//
//  1. The page asks for a challenge: a random nonce, the salt and the rounds.
//  2. It makes key = PBKDF2-HMAC-SHA256(password, salt, rounds) and sends
//     proof = HMAC-SHA256(key, nonce). Each nonce is good for one try.
//  3. The server makes the same proof. If they are equal, it answers with
//     a session id and its time. Both sides then make the session key
//     HMAC-SHA256(key, "session " + nonce), which is never sent.
//  4. The page signs each request with the session key: the header
//     X-LinHT-Auth (or the last query parameter auth=, for WebSockets, event
//     streams and downloads) is "id.time.random.body.mac", where mac is the
//     HMAC of method, path with query, time, random and body in lines. body
//     is "b" and the SHA-256 of the body in hex, also of an upload. The
//     server takes a time only within a minute of its own, and each time
//     and random only once.
//  5. The answers to signed requests are signed records (framed.go) and
//     the messages of a WebSocket are signed one by one (socket.go), both
//     bound to the MAC of their request.
//
// Somebody who listens gets the nonce, the proof and the signatures. To
// guess the password from them, each guess costs the rounds of PBKDF2, and
// the password made by the radio has 59 bits. A request heard once does not
// work again, and no request, answer or message can be made or changed
// without the session key: a station that also sends can only stop them.
// Everybody hears what the page shows, as nothing may be encrypted. Not
// covered: the files of the page itself (login.html and its scripts), which
// the browser loads as they are.
//
// The password is in a file (one line, made at the first start), so that
// linht-menu can show it on the screen of the radio: whoever holds the
// radio may know it. It is shown and changed in the page only over USB.
package auth

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"math/big"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"linht-web/internal/web"
)

const (
	Rounds     = 50000          // of PBKDF2, a fraction of a second in a browser
	window     = time.Minute    // of the time of a signed request
	maxSeen    = 20000          // signed requests remembered against a replay
	idle       = 12 * time.Hour // a session ends when it is not used this long
	nonceLife  = 2 * time.Minute
	maxNonces  = 64
	maxSession = 32
	maxFails   = 5  // wrong passwords per minute, then a pause
	MinLen     = 8  // of a password chosen by the owner
	MaxLen     = 26 // what linht-menu shows in one row
)

type session struct {
	key  []byte // HMAC(key of the password, "session " + nonce)
	last time.Time
	seen map[string]time.Time // time.random of the requests of the last two windows
}

// alphabet of the passwords the radio makes: no 0 O 1 l i, which are easy
// to mix up on the small screen
const alphabet = "abcdefghjkmnpqrstuvwxyz23456789"

// Auth is the login of the page.
type Auth struct {
	File   string // the password, one line
	Salt   string // the chip serial number of the i.MX93: unique to the radio
	OpenOn string // the interface whose addresses need no login, as the radio itself, "" for none

	Now   func() time.Time                    // for the tests
	Addrs func(name string) ([]net.IP, error) // the addresses of an interface

	mu       sync.Mutex
	pass     string // as in the file
	key      []byte
	mtime    time.Time
	nonces   map[string]time.Time
	sessions map[string]*session
	fails    []time.Time
	addrs    []net.IP
	addrsAt  time.Time
}

func (a *Auth) now() time.Time {
	if a.Now != nil {
		return a.Now()
	}
	return time.Now()
}

// Normal is the password as it is compared: without spaces and dashes, so
// "abcd-efgh-jkmn" may be typed with or without them.
func Normal(p string) string {
	return strings.Map(func(r rune) rune {
		if r == '-' || r == ' ' || r == '\t' {
			return -1
		}
		return r
	}, p)
}

// Check tells what is wrong with a password the owner chose.
func Check(p string) error {
	n := Normal(p)
	if len(p) > MaxLen {
		return fmt.Errorf("The password may have at most %d characters", MaxLen)
	}
	if len(n) < MinLen {
		return fmt.Errorf("The password needs at least %d characters, not counting spaces and dashes", MinLen)
	}
	for _, c := range []byte(p) {
		if c < 0x20 || c > 0x7e {
			return fmt.Errorf("The password may have only the letters, digits and signs of a US keyboard")
		}
	}
	return nil
}

// Generate makes a password of 12 characters, as abcd-efgh-jkmn.
func Generate() (string, error) {
	var b strings.Builder
	for i := 0; i < 12; i++ {
		if i > 0 && i%4 == 0 {
			b.WriteByte('-')
		}
		n, err := rand.Int(rand.Reader, big.NewInt(int64(len(alphabet))))
		if err != nil {
			return "", err
		}
		b.WriteByte(alphabet[n.Int64()])
	}
	return b.String(), nil
}

// Key is PBKDF2-HMAC-SHA256 with 32 bytes of output (RFC 8018), the same as
// pbkdf2() in web/js/login.js.
func Key(password, salt string, rounds int) []byte {
	mac := hmac.New(sha256.New, []byte(Normal(password)))
	mac.Write([]byte(salt))
	mac.Write(binary.BigEndian.AppendUint32(nil, 1))
	u := mac.Sum(nil)
	t := bytes.Clone(u)
	for i := 1; i < rounds; i++ {
		mac.Reset()
		mac.Write(u)
		u = mac.Sum(u[:0])
		for j := range t {
			t[j] ^= u[j]
		}
	}
	return t
}

// SessionKey is the key the requests of a session are signed with.
func SessionKey(key []byte, nonce string) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte("session " + nonce))
	return mac.Sum(nil)
}

// Proof is what the page sends for a nonce.
func Proof(key []byte, nonce string) string {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(nonce))
	return hex.EncodeToString(mac.Sum(nil))
}

// Load reads the password, and makes one when there is none. It is called
// at the start and again when the file has changed.
func (a *Auth) Load() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.load()
}

func (a *Auth) load() error {
	st, err := os.Stat(a.File)
	if err == nil && st.ModTime().Equal(a.mtime) && a.key != nil {
		return nil
	}
	data, err := os.ReadFile(a.File)
	p := strings.TrimSpace(string(data))
	if os.IsNotExist(err) || err == nil && Normal(p) == "" {
		if p, err = Generate(); err == nil {
			err = a.write(p)
		}
	}
	if err != nil {
		return fmt.Errorf("the password of the page: %w", err)
	}
	a.pass, a.key = p, Key(p, a.Salt, Rounds)
	if st, err := os.Stat(a.File); err == nil {
		a.mtime = st.ModTime()
	}
	return nil
}

// write saves the password, readable only by root
func (a *Auth) write(p string) error {
	tmp := a.File + ".new"
	if err := os.MkdirAll(filepath.Dir(a.File), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(tmp, []byte(p+"\n"), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, a.File)
}

// Open tells if the request came in on the interface that needs no login,
// or from the radio itself.
func (a *Auth) Open(r *http.Request) bool {
	local, ok := r.Context().Value(http.LocalAddrContextKey).(*net.TCPAddr)
	if !ok {
		return false
	}
	if a.OpenOn == "" { // a login everywhere, also on this computer
		return false
	}
	if local.IP.IsLoopback() {
		return true
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.now().Sub(a.addrsAt) > 5*time.Second {
		a.addrs, a.addrsAt = a.interfaceAddrs(), a.now()
	}
	for _, ip := range a.addrs {
		if ip.Equal(local.IP) {
			return true
		}
	}
	return false
}

// interfaceAddrs are the IPv4 addresses of OpenOn. IPv6 is left out: the
// link-local address of usb0 could be reached from another interface, and
// the laptop finds the radio by IPv4 (linht.local, 10.17.17.17) anyway.
func (a *Auth) interfaceAddrs() []net.IP {
	if a.Addrs != nil {
		ips, _ := a.Addrs(a.OpenOn)
		return ips
	}
	ifc, err := net.InterfaceByName(a.OpenOn)
	if err != nil {
		return nil
	}
	list, err := ifc.Addrs()
	if err != nil {
		return nil
	}
	var ips []net.IP
	for _, ad := range list {
		if n, ok := ad.(*net.IPNet); ok && n.IP.To4() != nil {
			ips = append(ips, n.IP)
		}
	}
	return ips
}

// Header is the header of a signed request.
const Header = "X-Linht-Auth"

// signature takes the signature out of the request: the header, or the
// last query parameter auth=, which it removes from the URL
func signature(r *http.Request) string {
	if v := r.Header.Get(Header); v != "" {
		return v
	}
	q := r.URL.RawQuery
	k := strings.LastIndex(q, "auth=")
	if k < 0 || k > 0 && q[k-1] != '&' || strings.Contains(q[k:], "&") {
		return ""
	}
	v := q[k+5:]
	r.URL.RawQuery = strings.TrimSuffix(q[:k], "&")
	return v
}

// Sign makes the MAC of a request, as sign() in web/js/session.js.
func Sign(key []byte, method, target, t, rnd, body string) string {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(method + "\n" + target + "\n" + t + "\n" + rnd + "\n" + body))
	return hex.EncodeToString(mac.Sum(nil))
}

// Signed is a request with a good signature.
type Signed struct {
	ID  string
	Key []byte // the session key
	Tag string // the MAC of the request: its answer and its WebSocket are bound to it
}

// verify checks the signature of a request. The body of an upload
// (application/octet-stream) is checked while it is read: a body that is not
// the signed one fails at its end, before the handler keeps it. Other bodies
// are read here, up to 1 MiB.
func (a *Auth) verify(r *http.Request) *Signed {
	s, _ := a.check(r)
	return s
}

// check is verify, and tells if a request failed only because it came a
// second time. A browser sends a request again by itself when its
// connection broke: that must not end the session.
func (a *Auth) check(r *http.Request) (*Signed, bool) {
	f := strings.Split(signature(r), ".")
	if len(f) != 5 {
		return nil, false
	}
	id, t, rnd, body, mac := f[0], f[1], f[2], f[3], f[4]
	ms, err := strconv.ParseInt(t, 10, 64)
	if err != nil || len(rnd) < 8 || len(rnd) > 32 || len(body) != 65 || body[0] != 'b' {
		return nil, false
	}
	want, err := hex.DecodeString(body[1:])
	if err != nil {
		return nil, false
	}
	target := r.URL.EscapedPath()
	if r.URL.RawQuery != "" {
		target += "?" + r.URL.RawQuery
	}

	a.mu.Lock()
	s, ok := a.sessions[id]
	now := a.now()
	if ok && now.Sub(s.last) > idle {
		delete(a.sessions, id)
		ok = false
	}
	at := time.UnixMilli(ms)
	once := t + "." + rnd
	again := false
	if ok {
		_, used := s.seen[once]
		ok = !at.Before(now.Add(-window)) && !at.After(now.Add(window)) &&
			hmac.Equal([]byte(Sign(s.key, r.Method, target, t, rnd, body)), []byte(mac))
		again, ok = ok && used, ok && !used
	}
	if ok {
		if len(s.seen) >= maxSeen/4 {
			for k, v := range s.seen {
				if now.Sub(v) > 2*window || len(s.seen) >= maxSeen {
					delete(s.seen, k)
				}
			}
		}
		s.seen[once] = at
		s.last = now
	}
	a.mu.Unlock()
	if !ok {
		return nil, again
	}

	if r.Header.Get("Content-Type") == "application/octet-stream" {
		r.Body = &checked{r: r.Body, h: sha256.New(), want: want}
	} else {
		data, err := io.ReadAll(io.LimitReader(r.Body, 1<<20+1))
		sum := sha256.Sum256(data)
		if err != nil || len(data) > 1<<20 || !bytes.Equal(sum[:], want) {
			return nil, false
		}
		r.Body = io.NopCloser(bytes.NewReader(data))
	}
	return &Signed{ID: id, Key: s.key, Tag: mac}, false
}

// ErrNotSigned ends an upload whose body is not the one that was signed.
var ErrNotSigned = errors.New("the upload is not the signed one: it was changed on its way")

// checked reads a body and fails at its end when it is not the signed one
type checked struct {
	r    io.ReadCloser
	h    hash.Hash
	want []byte
	bad  bool
}

func (c *checked) Read(p []byte) (int, error) {
	if c.bad {
		return 0, ErrNotSigned
	}
	n, err := c.r.Read(p)
	c.h.Write(p[:n])
	if err == io.EOF && !bytes.Equal(c.h.Sum(nil), c.want) {
		c.bad = true
		return n, ErrNotSigned
	}
	return n, err
}

func (c *checked) Close() error { return c.r.Close() }

type ctxKey struct{}

// From is the signed request a handler serves, or nil (over USB).
func From(r *http.Request) *Signed {
	s, _ := r.Context().Value(ctxKey{}).(*Signed)
	return s
}

// Allowed tells if the request may use the radio.
func (a *Auth) Allowed(r *http.Request) bool { return a.Open(r) || a.verify(r) != nil }

// Wrap lets requests to the API through that need no login or are signed,
// the others get 401. The answer to a signed request is signed too (see
// framed.go), a WebSocket signs its messages (socket.go). The files of the
// page are served to all: they are the same in every radio, and the page
// goes to login.html by itself when it has no session.
func (a *Auth) Wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		if !strings.HasPrefix(p, "/api/") || p == "/api/auth" || strings.HasPrefix(p, "/api/auth/") {
			next.ServeHTTP(w, r)
			return
		}
		if signature(r.Clone(r.Context())) != "" {
			s, again := a.check(r)
			if again {
				web.Fail(w, r, web.Errorf(http.StatusBadRequest, "This request came twice, the second time was refused"))
				return
			}
			if s != nil {
				r = r.WithContext(context.WithValue(r.Context(), ctxKey{}, s))
				if r.Header.Get("Upgrade") != "" {
					next.ServeHTTP(w, r)
					return
				}
				f := &framed{w: w, s: s}
				next.ServeHTTP(f, r)
				f.end()
				// the rest of an upload that the handler did not take: a
				// connection that is closed under it makes the browser send it
				// again
				if c, ok := r.Body.(*checked); ok {
					io.Copy(io.Discard, c.r)
				}
				return
			}
		} else if a.Open(r) {
			next.ServeHTTP(w, r)
			return
		}
		web.Fail(w, r, web.Errorf(http.StatusUnauthorized, "Log in first"))
	})
}

func random(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// Routes adds the login to mux.
func (a *Auth) Routes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/auth", web.Handle(func(w http.ResponseWriter, r *http.Request) (any, error) {
		return map[string]bool{"open": a.Open(r), "in": a.Allowed(r)}, nil
	}))
	mux.HandleFunc("POST /api/auth/challenge", web.Handle(a.challenge))
	mux.HandleFunc("POST /api/auth/login", web.Handle(a.login))
	mux.HandleFunc("POST /api/auth/logout", web.Handle(func(w http.ResponseWriter, r *http.Request) (any, error) {
		if s := a.verify(r); s != nil {
			a.mu.Lock()
			delete(a.sessions, s.ID)
			a.mu.Unlock()
		}
		return nil, nil
	}))
	mux.HandleFunc("GET /api/auth/password", web.Handle(func(w http.ResponseWriter, r *http.Request) (any, error) {
		if !a.Open(r) {
			return nil, web.Errorf(http.StatusForbidden, "The password is shown only over USB")
		}
		a.mu.Lock()
		defer a.mu.Unlock()
		if err := a.load(); err != nil {
			return nil, err
		}
		return map[string]string{"password": a.pass}, nil
	}))
	mux.HandleFunc("PUT /api/auth/password", web.Handle(a.setPassword))
}

func (a *Auth) challenge(w http.ResponseWriter, r *http.Request) (any, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if err := a.load(); err != nil {
		return nil, err
	}
	now := a.now()
	if a.nonces == nil {
		a.nonces = map[string]time.Time{}
	}
	var oldest string
	for n, t := range a.nonces {
		if now.Sub(t) > nonceLife {
			delete(a.nonces, n)
		} else if oldest == "" || t.Before(a.nonces[oldest]) {
			oldest = n
		}
	}
	if len(a.nonces) >= maxNonces {
		delete(a.nonces, oldest)
	}
	n := random(16)
	a.nonces[n] = now
	return map[string]any{"nonce": n, "salt": a.Salt, "rounds": Rounds}, nil
}

func (a *Auth) login(w http.ResponseWriter, r *http.Request) (any, error) {
	var req struct {
		Nonce string `json:"nonce"`
		Proof string `json:"proof"`
	}
	if err := web.Decode(w, r, &req); err != nil {
		return nil, err
	}
	a.mu.Lock()
	now := a.now()
	recent := a.fails[:0]
	for _, t := range a.fails {
		if now.Sub(t) < time.Minute {
			recent = append(recent, t)
		}
	}
	a.fails = recent
	if len(a.fails) >= maxFails {
		a.mu.Unlock()
		return nil, web.Errorf(http.StatusTooManyRequests, "Too many wrong passwords. Wait a minute")
	}
	t, ok := a.nonces[req.Nonce]
	delete(a.nonces, req.Nonce)
	if !ok || now.Sub(t) > nonceLife {
		a.mu.Unlock()
		return nil, web.Errorf(http.StatusBadRequest, "The login took too long. Try again")
	}
	if !hmac.Equal([]byte(Proof(a.key, req.Nonce)), []byte(strings.ToLower(req.Proof))) {
		a.fails = append(a.fails, now)
		a.mu.Unlock()
		time.Sleep(time.Second)
		return nil, web.Errorf(http.StatusUnauthorized, "Wrong password")
	}
	if a.sessions == nil {
		a.sessions = map[string]*session{}
	}
	if len(a.sessions) >= maxSession {
		var oldest string
		for id, s := range a.sessions {
			if oldest == "" || s.last.Before(a.sessions[oldest].last) {
				oldest = id
			}
		}
		delete(a.sessions, oldest)
	}
	id := random(16)
	a.sessions[id] = &session{key: SessionKey(a.key, req.Nonce), last: now, seen: map[string]time.Time{}}
	a.mu.Unlock()
	return map[string]any{"session": id, "time": now.UnixMilli()}, nil
}

// setPassword sets the password the owner chose, or makes a new one when it
// is empty. All sessions end. Only over USB: a new password sent over a
// radio link would be heard.
func (a *Auth) setPassword(w http.ResponseWriter, r *http.Request) (any, error) {
	if !a.Open(r) {
		return nil, web.Errorf(http.StatusForbidden, "The password can be changed only over USB")
	}
	var req struct {
		Password string `json:"password"`
	}
	if err := web.Decode(w, r, &req); err != nil {
		return nil, err
	}
	p := strings.TrimSpace(req.Password)
	if p == "" {
		var err error
		if p, err = Generate(); err != nil {
			return nil, err
		}
	} else if err := Check(p); err != nil {
		return nil, web.Errorf(http.StatusBadRequest, "%s", err.Error())
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if err := a.write(p); err != nil {
		return nil, err
	}
	a.key = nil // read again
	if err := a.load(); err != nil {
		return nil, err
	}
	a.sessions = nil
	return map[string]string{"password": a.pass}, nil
}
