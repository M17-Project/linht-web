// Package web has what all parts of the HTTP API share: answers, errors,
// request checks and event streams.
package web

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"time"
)

// Err is an error with the HTTP status it is answered with.
type Err struct {
	Code int
	Msg  string
	Data any // more for the page to act on, e.g. the values in conflict
}

func (e *Err) Error() string { return e.Msg }

// Errorf makes an Err.
func Errorf(code int, format string, args ...any) error {
	return &Err{Code: code, Msg: fmt.Sprintf(format, args...)}
}

// Handle makes a handler of a function that returns its answer or an error.
// A nil answer is sent as {}.
func Handle(f func(w http.ResponseWriter, r *http.Request) (any, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		v, err := f(w, r)
		if err != nil {
			Fail(w, r, err)
			return
		}
		if v == nil {
			v = struct{}{}
		}
		send(w, http.StatusOK, v)
	}
}

// Fail answers with an error.
func Fail(w http.ResponseWriter, r *http.Request, err error) {
	var e *Err
	if !errors.As(err, &e) {
		e = &Err{Code: http.StatusInternalServerError, Msg: err.Error()}
	}
	if e.Code >= 500 && r.Context().Err() == nil { // not when the browser is gone
		slog.Error("request failed", "method", r.Method, "path", r.URL.Path, "error", e.Msg)
	}
	send(w, e.Code, struct {
		Error string `json:"error"`
		Data  any    `json:"data,omitempty"`
	}{e.Msg, e.Data})
}

func send(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

// Decode reads a JSON body, up to 1 MiB.
func Decode(w http.ResponseWriter, r *http.Request, v any) error {
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		return Errorf(http.StatusBadRequest, "The request is not valid: %v", err)
	}
	return nil
}

// Body returns the body of an upload. Reading fails when nothing arrives for
// a minute: a computer that went away must not block the next upload.
func Body(w http.ResponseWriter, r *http.Request) io.Reader {
	return &body{r.Body, http.NewResponseController(w)}
}

type body struct {
	r  io.Reader
	rc *http.ResponseController
}

func (b *body) Read(p []byte) (int, error) {
	b.rc.SetReadDeadline(time.Now().Add(time.Minute))
	return b.r.Read(p)
}

// Events is a stream of server-sent events.
type Events struct {
	w  http.ResponseWriter
	rc *http.ResponseController
}

// NewEvents starts an event stream.
func NewEvents(w http.ResponseWriter) *Events {
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	e := &Events{w, http.NewResponseController(w)}
	e.Ping()
	return e
}

// Send writes one event.
func (e *Events) Send(event string, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return e.write("event: %s\ndata: %s\n\n", event, data)
}

// Ping writes a comment, so that a page that went away is noticed.
func (e *Events) Ping() error { return e.write(":\n\n") }

func (e *Events) write(format string, args ...any) error {
	e.rc.SetWriteDeadline(time.Now().Add(20 * time.Second))
	if _, err := fmt.Fprintf(e.w, format, args...); err != nil {
		return err
	}
	return e.rc.Flush()
}
