package auth

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"net/http"
	"strconv"
)

// The answer to a signed request is a row of records, each signed:
//
//	kind (1 byte) | length (4 bytes, big endian) | data | MAC (32 bytes)
//
// MAC = HMAC-SHA256(session key, "r\n" + tag + "\n" + number + "\n" + kind
// + "\n" + data), where tag is the MAC of the request and number counts the
// records from 0. The first record (kind 'h') holds the status and the
// headers of the answer as JSON, then come the data ('d'), and the last one
// ('e') is empty: an answer that was cut short has no end. HTTP itself
// always says 200 and X-Linht-Framed: 1, the real status is in the first
// record, so that a 204 or 304 may carry the records too. readFramed() in
// web/js/session.js reads them.

// FramedHeader marks a signed answer.
const FramedHeader = "X-Linht-Framed"

// RecordMAC is the MAC of one record, as in web/js/session.js.
func RecordMAC(key []byte, tag string, n uint64, kind byte, data []byte) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte("r\n" + tag + "\n" + strconv.FormatUint(n, 10) + "\n" + string(kind) + "\n"))
	mac.Write(data)
	return mac.Sum(nil)
}

type framed struct {
	w     http.ResponseWriter
	s     *Signed
	n     uint64
	wrote bool
	err   error
}

func (f *framed) Header() http.Header { return f.w.Header() }

func (f *framed) record(kind byte, data []byte) error {
	if f.err != nil {
		return f.err
	}
	head := make([]byte, 5, 5+len(data)+32)
	head[0] = kind
	binary.BigEndian.PutUint32(head[1:], uint32(len(data)))
	out := append(append(head, data...), RecordMAC(f.s.Key, f.s.Tag, f.n, kind, data)...)
	f.n++
	_, f.err = f.w.Write(out)
	return f.err
}

func (f *framed) WriteHeader(code int) {
	if f.wrote {
		return
	}
	f.wrote = true
	h := f.w.Header()
	head := map[string]string{}
	for k, v := range h {
		head[k] = v[0]
	}
	h.Del("Content-Length")
	h.Del("ETag")
	h.Del("Last-Modified")
	h.Set(FramedHeader, "1")
	h.Set("Cache-Control", "no-store")
	f.w.WriteHeader(http.StatusOK)
	data, _ := json.Marshal(struct {
		Status int               `json:"status"`
		Header map[string]string `json:"header"`
	}{code, head})
	f.record('h', data)
}

// Write sends what the handler writes, in records of at most 64 KiB
func (f *framed) Write(p []byte) (int, error) {
	if !f.wrote {
		f.WriteHeader(http.StatusOK)
	}
	for done := 0; done < len(p); {
		n := min(len(p)-done, 64<<10)
		if err := f.record('d', p[done:done+n]); err != nil {
			return done, err
		}
		done += n
	}
	return len(p), nil
}

// FlushError lets event streams through at once.
func (f *framed) FlushError() error {
	if !f.wrote {
		f.WriteHeader(http.StatusOK)
	}
	return http.NewResponseController(f.w).Flush()
}

// Unwrap gives http.ResponseController the deadlines of the connection.
func (f *framed) Unwrap() http.ResponseWriter { return f.w }

func (f *framed) end() {
	if !f.wrote {
		f.WriteHeader(http.StatusOK)
	}
	f.record('e', nil)
}
