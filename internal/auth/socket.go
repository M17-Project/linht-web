package auth

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"strconv"
	"sync"

	"github.com/coder/websocket"
)

// Socket is a WebSocket whose messages are signed when it was opened by a
// signed request. Each message starts with its MAC: 32 bytes in a binary
// message, 64 hex digits in a text message.
//
// MAC = HMAC-SHA256(session key, "ws\n" + tag + "\n" + side + "\n" + number
// + "\n" + type + "\n" + data), where tag is the MAC of the request that
// opened it, side is "c" for what the page sends and "s" for what the radio
// sends, number counts the messages of that side from 0 and type is "t" or
// "b". A message that was changed, left out, sent again or put in another
// order fails, and the socket closes. SignedSocket in web/js/api.js is the
// other end.
type Socket struct {
	*websocket.Conn
	s *Signed

	wmu  sync.Mutex
	sent uint64
	got  uint64 // only the one reader counts
}

// Accept opens the WebSocket of a request.
func Accept(w http.ResponseWriter, r *http.Request) (*Socket, error) {
	c, err := websocket.Accept(w, r, nil)
	if err != nil {
		return nil, err
	}
	return &Socket{Conn: c, s: From(r)}, nil
}

// MessageMAC is the MAC of one message.
func MessageMAC(key []byte, tag, side string, n uint64, typ websocket.MessageType, data []byte) []byte {
	t := "b"
	if typ == websocket.MessageText {
		t = "t"
	}
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte("ws\n" + tag + "\n" + side + "\n" + strconv.FormatUint(n, 10) + "\n" + t + "\n"))
	mac.Write(data)
	return mac.Sum(nil)
}

var errMessage = errors.New("a message of the page is not signed: it was changed on its way")

// Read returns the next message, without its MAC.
func (c *Socket) Read(ctx context.Context) (websocket.MessageType, []byte, error) {
	typ, data, err := c.Conn.Read(ctx)
	if err != nil || c.s == nil {
		return typ, data, err
	}
	var mac []byte
	switch {
	case typ == websocket.MessageBinary && len(data) >= 32:
		mac, data = data[:32], data[32:]
	case typ == websocket.MessageText && len(data) >= 64:
		if mac, err = hex.DecodeString(string(data[:64])); err != nil {
			mac = nil
		}
		data = data[64:]
	}
	if mac == nil || !hmac.Equal(mac, MessageMAC(c.s.Key, c.s.Tag, "c", c.got, typ, data)) {
		c.Conn.Close(websocket.StatusPolicyViolation, "not signed")
		return 0, nil, errMessage
	}
	c.got++
	return typ, data, nil
}

// Write sends a message with its MAC. Messages from several goroutines go
// out in the order of their numbers.
func (c *Socket) Write(ctx context.Context, typ websocket.MessageType, data []byte) error {
	if c.s == nil {
		return c.Conn.Write(ctx, typ, data)
	}
	c.wmu.Lock()
	defer c.wmu.Unlock()
	mac := MessageMAC(c.s.Key, c.s.Tag, "s", c.sent, typ, data)
	var out []byte
	if typ == websocket.MessageText {
		out = append([]byte(hex.EncodeToString(mac)), data...)
	} else {
		out = append(mac, data...)
	}
	c.sent++
	return c.Conn.Write(ctx, typ, out)
}
