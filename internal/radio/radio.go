// Package radio shows the state of the SX1255 and its surroundings, and lets
// a page take over the radio to change it.
//
// The chip belongs to linht-menu. Reading its registers disturbs nobody, so
// the page may always do that. To write, a page has to take over: the menu is
// stopped until the page gives the radio back. The takeover lasts as long as
// the connection of the page. When that is lost, or this server ends, the
// transmitter is switched off and the menu is started again.
package radio

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"

	"linht-web/internal/auth"
	"linht-web/internal/units"
	"linht-web/internal/web"
)

const (
	menu  = "linht-menu.service"
	proxy = "linht-zmq-proxy.service"
)

// owners are the services that use the chip, in the order they are stopped.
// The first ones start the menu again when they end.
var owners = []string{"linht-fart-ui.service", "linht-doom.service", "linht-fart.service", menu, proxy}

// Radio is the transceiver.
type Radio struct {
	HW      Hardware
	RunFile string        // tells the next start of this server that the radio was taken over
	Busy    func() string // why the radio cannot be taken over now, "" if it can

	mu     sync.Mutex // one user of the chip at a time, and the fields below
	held   bool
	tx     bool        // antenna switch
	att    [2]*float64 // dB, nil: not known
	cancel context.CancelFunc
	done   chan struct{} // closed when the session has ended
}

// State is what the page shows.
type State struct {
	Held   bool        `json:"held"`
	Users  []string    `json:"users"`           // services that use the chip
	Chip   *Chip       `json:"chip"`            // nil if it does not answer
	Error  string      `json:"error,omitempty"` // why
	Switch string      `json:"switch"`          // rx, tx or "" if not known
	Att    [2]*float64 `json:"attenuators"`
}

func active(ctx context.Context) []string { return units.Active(ctx, owners...) }

func (r *Radio) state(ctx context.Context) State {
	users := active(ctx)
	r.mu.Lock()
	defer r.mu.Unlock()
	s := State{Held: r.held, Users: users}
	var err error
	if s.Chip, err = readChip(r.HW); err != nil {
		s.Error = err.Error()
	}
	if r.held {
		s.Att, s.Switch = r.att, "rx"
		if r.tx {
			s.Switch = "tx"
		}
	}
	return s
}

// Held tells whether a page has taken over the radio.
func (r *Radio) Held() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.held
}

// Deny refuses to start what would use the chip during a takeover.
func (r *Radio) Deny(unit, action string) error {
	if action != "start" && action != "restart" || !r.Held() {
		return nil
	}
	for _, u := range owners {
		if u == unit {
			return web.Errorf(http.StatusConflict, "The radio is taken over. Release it in the SX1255 app first")
		}
	}
	return nil
}

// safe switches the transmitter off: in the chip, then the antenna switch,
// then with linht-tx-off, which also knows the amplifier of the board.
func (r *Radio) safe() error {
	err := update(r.HW, regMode, modeTX|modePA, 0)
	if e := r.HW.Switch(false); e == nil {
		r.tx = false
	} else {
		err = errors.Join(err, e)
	}
	return errors.Join(err, txOff())
}

func txOff() error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if out, err := exec.CommandContext(ctx, "linht-tx-off").CombinedOutput(); err != nil {
		return fmt.Errorf("linht-tx-off: %s", strings.TrimSpace(string(out)+" "+err.Error()))
	}
	return nil
}

// take stops the programs that use the chip.
func (r *Radio) take(cancel context.CancelFunc) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.held {
		return errors.New("another page has taken over the radio")
	}
	if r.Busy != nil {
		if why := r.Busy(); why != "" {
			return errors.New(why)
		}
	}
	// goes on to its end also when the page is closed meanwhile
	ctx := context.Background()
	var back []string
	for _, u := range active(ctx) {
		switch u {
		case proxy, "linht-fart.service":
			back = append(back, proxy)
		default:
			back = append(back, menu)
		}
	}
	data, _ := json.Marshal(back)
	if err := os.WriteFile(r.RunFile, data, 0o600); err != nil {
		return err
	}
	r.held, r.att, r.cancel, r.done = true, [2]*float64{}, cancel, make(chan struct{})
	slog.Info("radio taken over", "stopped", back)
	for try := 0; ; try++ {
		users := active(ctx)
		if len(users) == 0 {
			break
		}
		err := units.Ctl(ctx, append([]string{"stop"}, users...)...)
		if err == nil && try == 5 {
			err = fmt.Errorf("%s does not stop", strings.Join(users, ", "))
		}
		if err != nil {
			return errors.Join(err, r.giveBack())
		}
		time.Sleep(300 * time.Millisecond) // one that ended may start the menu
	}
	if err := r.safe(); err != nil {
		return errors.Join(err, r.giveBack())
	}
	return nil
}

// giveBack makes the radio safe and starts its programs again.
func (r *Radio) giveBack() error {
	err := r.safe()
	if err != nil {
		slog.Error("the transmitter may still be on", "error", err)
	}
	data, e := os.ReadFile(r.RunFile)
	var back []string
	if e == nil {
		e = json.Unmarshal(data, &back)
	}
	if e != nil {
		back = []string{proxy, menu}
	}
	if len(back) > 0 {
		if e := units.Ctl(context.Background(), append([]string{"start", "--no-block"}, back...)...); e != nil {
			err = errors.Join(err, e)
			slog.Error("the radio's programs did not start", "error", e)
		}
	}
	os.Remove(r.RunFile)
	if r.held {
		r.held = false
		close(r.done)
	}
	slog.Info("radio given back", "started", back)
	return err
}

// Recover gives the radio back if this server was killed during a takeover.
func (r *Radio) Recover() {
	if _, err := os.Stat(r.RunFile); err == nil {
		r.mu.Lock()
		defer r.mu.Unlock()
		slog.Warn("the radio was still taken over")
		r.giveBack()
	}
}

// Close ends a takeover and waits until the radio is given back.
func (r *Radio) Close() {
	r.mu.Lock()
	held, cancel, done := r.held, r.cancel, r.done
	r.mu.Unlock()
	if held {
		cancel()
		<-done
	}
}

// stopTX is the emergency stop. It does not need a takeover: programs that
// may transmit are ended, and the menu comes back.
func (r *Radio) stopTX(ctx context.Context) error {
	ctx = context.WithoutCancel(ctx)
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.held {
		return r.safe()
	}
	err := txOff()
	users := active(ctx)
	var stop []string
	for _, u := range users {
		if u != proxy {
			stop = append(stop, u)
		}
	}
	if len(stop) > 0 {
		// their end switches the transmitter off once more
		if e := units.Ctl(ctx, append([]string{"stop"}, stop...)...); e != nil {
			err = errors.Join(err, e)
		}
		err = errors.Join(err, txOff())
		if e := units.Ctl(ctx, "start", "--no-block", proxy, menu); e != nil {
			err = errors.Join(err, e)
		}
	}
	return err
}

// command is what a page that has taken over wants to have done.
type command struct {
	ID      int     `json:"id"`
	Cmd     string  `json:"cmd"`
	Name    string  `json:"name"`
	Value   float64 `json:"value"`
	On      bool    `json:"on"`
	Address int     `json:"address"`
	Confirm bool    `json:"confirm"` // the user was asked if it may transmit
}

var errConfirm = errors.New("this can make the radio transmit")

// transmits tells whether a command switches on a part of the transmitter.
func (c command) transmits(mode byte) bool {
	const bits = modeTX | modePA
	switch c.Cmd {
	case "mode":
		return modes[c.Name]&bits != 0
	case "enable":
		return c.On && c.Name != "rx"
	case "switch":
		return c.On
	case "write":
		return c.Address == regMode && byte(c.Value)&bits&^mode != 0
	}
	return false
}

func (r *Radio) run(c command) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.held {
		return errors.New("the radio is not taken over any more")
	}
	mode, err := r.HW.Read(regMode)
	if err != nil {
		return err
	}
	if c.transmits(mode) {
		if !c.Confirm {
			return errConfirm
		}
		slog.Warn("transmitter", "command", c.Cmd, "name", c.Name)
	}
	switch c.Cmd {
	case "safe":
		return r.safe()
	case "mode":
		bits, ok := modes[c.Name]
		if !ok {
			return fmt.Errorf("unknown mode %q", c.Name)
		}
		return update(r.HW, regMode, 15, bits)
	case "enable":
		bit, ok := map[string]byte{"rx": modeRX, "tx": modeTX, "pa": modePA}[c.Name]
		if !ok {
			return fmt.Errorf("unknown part %q", c.Name)
		}
		if c.On {
			return update(r.HW, regMode, bit, bit)
		}
		return update(r.HW, regMode, bit, 0)
	case "freq":
		switch c.Name {
		case "rx":
			return setFreq(r.HW, regFreqRX, c.Value)
		case "tx":
			return setFreq(r.HW, regFreqTX, c.Value)
		}
		return fmt.Errorf("unknown frequency %q", c.Name)
	case "gain":
		return setGain(r.HW, c.Name, c.Value)
	case "switch":
		if err := r.HW.Switch(c.On); err != nil {
			return err
		}
		r.tx = c.On
		return nil
	case "attenuate":
		if !(c.Value >= 0 && c.Value <= 31.5) || c.Value*2 != float64(int(c.Value*2)) {
			return errors.New("the attenuation must be from 0 to 31.5 dB in steps of 0.5 dB")
		}
		var n []int
		switch c.Name {
		case "1":
			n = []int{1}
		case "2":
			n = []int{2}
		case "both":
			n = []int{1, 2}
		default:
			return fmt.Errorf("unknown attenuator %q", c.Name)
		}
		for _, i := range n {
			if err := r.HW.Attenuate(i, byte(c.Value*2)); err != nil {
				return err
			}
			v := c.Value
			r.att[i-1] = &v
		}
		return nil
	case "reset":
		return r.HW.Reset()
	case "write":
		if c.Address < 0 || c.Address > regLast || c.Address == regVersion || c.Address == regStat {
			return errors.New("this register cannot be written")
		}
		if c.Value < 0 || c.Value > 255 || c.Value != float64(int(c.Value)) {
			return errors.New("the value must be from 0x00 to 0xFF")
		}
		return r.HW.Write(byte(c.Address), byte(c.Value))
	}
	return fmt.Errorf("unknown command %q", c.Cmd)
}

// message is what a page that has taken over gets.
type message struct {
	Type    string `json:"type"` // held, refused, reply or state
	ID      int    `json:"id,omitempty"`
	Error   string `json:"error,omitempty"`
	Confirm bool   `json:"confirm,omitempty"`
	State   *State `json:"state,omitempty"`
}

// session is a takeover, from the first to the last moment of a WebSocket.
// The browser answers pings by itself, also in a tab in the background.
func (r *Radio) session(w http.ResponseWriter, req *http.Request) {
	conn, err := auth.Accept(w, req)
	if err != nil {
		return
	}
	defer conn.CloseNow()
	conn.SetReadLimit(4096)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	send := func(m message) error {
		ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		data, err := json.Marshal(m)
		if err != nil {
			return err
		}
		return conn.Write(ctx, websocket.MessageText, data)
	}

	if err := r.take(cancel); err != nil {
		send(message{Type: "refused", Error: err.Error()})
		conn.Close(websocket.StatusNormalClosure, "")
		return
	}
	defer func() {
		r.mu.Lock()
		r.giveBack()
		r.mu.Unlock()
	}()
	st := r.state(ctx)
	if send(message{Type: "held", State: &st}) != nil {
		return
	}

	go func() { // is the page still there?
		defer cancel()
		for {
			select {
			case <-ctx.Done():
				return
			case <-time.After(3 * time.Second):
			}
			pctx, stop := context.WithTimeout(ctx, 6*time.Second)
			err := conn.Ping(pctx)
			stop()
			if err != nil {
				return
			}
		}
	}()
	go func() {
		defer cancel()
		for {
			select {
			case <-ctx.Done():
				return
			case <-time.After(time.Second):
			}
			st := r.state(ctx)
			if send(message{Type: "state", State: &st}) != nil {
				return
			}
		}
	}()
	for {
		var c command
		typ, data, err := conn.Read(ctx)
		if err != nil {
			return
		}
		if typ != websocket.MessageText || json.Unmarshal(data, &c) != nil {
			conn.Close(websocket.StatusUnsupportedData, "not a command")
			return
		}
		m := message{Type: "reply", ID: c.ID}
		if err := r.run(c); err != nil {
			m.Error, m.Confirm = err.Error(), errors.Is(err, errConfirm)
		}
		st := r.state(ctx)
		m.State = &st
		if send(m) != nil {
			return
		}
	}
}

// Routes adds the HTTP API.
func (r *Radio) Routes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/radio", web.Handle(func(w http.ResponseWriter, req *http.Request) (any, error) {
		return r.state(req.Context()), nil
	}))
	mux.HandleFunc("GET /api/radio/session", r.session)
	mux.HandleFunc("POST /api/radio/stop-tx", web.Handle(func(w http.ResponseWriter, req *http.Request) (any, error) {
		return nil, r.stopTX(req.Context())
	}))
}
