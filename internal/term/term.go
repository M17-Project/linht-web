// Package term connects a terminal in the page with a shell on the radio.
//
// Messages of the page start with a byte that tells what follows: 0 input,
// 1 the size (columns and rows, 16 bits each), 2 how many bytes of output it
// has shown (32 bits). The server sends the output as it is, in binary
// messages. It reads no more from the shell while the page is far behind, so
// "cat" of a big file does not fill the memory of either side. The end of the
// shell is a text message, "exit". The page then closes the connection.
package term

import (
	"context"
	"encoding/binary"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"os/user"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/coder/websocket"
	"github.com/creack/pty"
	"golang.org/x/sys/unix"

	"linht-web/internal/auth"
	"linht-web/internal/web"
)

const (
	input = iota
	resize
	ack

	window      = 512 << 10 // bytes the page may be behind
	maxSessions = 16
)

// lag counts the bytes that the page has not shown yet.
type lag struct {
	mu    sync.Mutex
	bytes int
	less  chan struct{} // has an entry after the page has caught up a bit
}

func (l *lag) add(n int) {
	l.mu.Lock()
	l.bytes += n
	l.mu.Unlock()
	if n < 0 {
		select {
		case l.less <- struct{}{}:
		default:
		}
	}
}

// wait returns when the page is near enough, or false at the end of ctx.
func (l *lag) wait(ctx context.Context) bool {
	for {
		l.mu.Lock()
		near := l.bytes <= window
		l.mu.Unlock()
		if near {
			return true
		}
		select {
		case <-l.less:
		case <-ctx.Done():
			return false
		}
	}
}

// Terminals starts shells.
type Terminals struct {
	Shell string

	mu   sync.Mutex
	open int
}

func (t *Terminals) command() *exec.Cmd {
	cmd := exec.Command(t.Shell)
	cmd.Args[0] = "-" + t.Shell[strings.LastIndexByte(t.Shell, '/')+1:] // a login shell
	cmd.Dir = "/"
	home := os.Getenv("HOME")
	if u, err := user.Current(); home == "" && err == nil {
		home = u.HomeDir
	}
	if info, err := os.Stat(home); err == nil && info.IsDir() {
		cmd.Dir = home
	}
	for _, v := range os.Environ() { // without what systemd adds for this server
		switch name, _, _ := strings.Cut(v, "="); name {
		case "TERM", "COLORTERM", "HOME", "SHELL", "PWD", "OLDPWD", "INVOCATION_ID", "JOURNAL_STREAM", "SYSTEMD_EXEC_PID",
			"MEMORY_PRESSURE_WATCH", "MEMORY_PRESSURE_WRITE", "NOTIFY_SOCKET", "WATCHDOG_USEC", "WATCHDOG_PID":
		default:
			cmd.Env = append(cmd.Env, v)
		}
	}
	cmd.Env = append(cmd.Env, "TERM=xterm-256color", "COLORTERM=truecolor", "HOME="+home, "SHELL="+t.Shell)
	return cmd
}

// start runs the shell in a terminal. Reads of the returned file end when it
// is closed, which is not so for the one of package pty.
func start(cmd *exec.Cmd) (*os.File, error) {
	f, err := pty.StartWithSize(cmd, &pty.Winsize{Cols: 80, Rows: 24})
	if err != nil {
		return nil, err
	}
	defer f.Close()
	fd, err := unix.FcntlInt(f.Fd(), unix.F_DUPFD_CLOEXEC, 0)
	if err == nil {
		err = unix.SetNonblock(fd, true)
	}
	if err != nil {
		cmd.Process.Kill()
		cmd.Wait()
		return nil, err
	}
	return os.NewFile(uintptr(fd), f.Name()), nil
}

func setSize(tty *os.File, cols, rows uint16) {
	if conn, err := tty.SyscallConn(); err == nil {
		conn.Control(func(fd uintptr) {
			unix.IoctlSetWinsize(int(fd), unix.TIOCSWINSZ, &unix.Winsize{Col: cols, Row: rows})
		})
	}
}

func (t *Terminals) serve(w http.ResponseWriter, r *http.Request) {
	t.mu.Lock()
	if t.open >= maxSessions {
		t.mu.Unlock()
		web.Fail(w, r, web.Errorf(http.StatusTooManyRequests, "Too many terminals are open"))
		return
	}
	t.open++
	t.mu.Unlock()
	defer func() {
		t.mu.Lock()
		t.open--
		t.mu.Unlock()
	}()

	conn, err := auth.Accept(w, r)
	if err != nil {
		return
	}
	defer conn.CloseNow()
	conn.SetReadLimit(1 << 20)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	cmd := t.command()
	tty, err := start(cmd)
	if err != nil {
		slog.Error("terminal", "error", err)
		conn.Close(websocket.StatusInternalError, "The shell did not start")
		return
	}
	exited := make(chan struct{})
	go func() {
		cmd.Wait()
		close(exited)
	}()
	defer func() { // the page is gone: so are its programs
		tty.Close()
		select {
		case <-exited:
			return
		default:
		}
		syscall.Kill(-cmd.Process.Pid, syscall.SIGHUP)
		select {
		case <-exited:
		case <-time.After(2 * time.Second):
			syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
			<-exited
		}
	}()

	behind := &lag{less: make(chan struct{}, 1)}
	finished := make(chan struct{})
	go func() {
		output(ctx, conn, tty, behind)
		close(finished)
	}()
	go func() {
		defer cancel()
		select {
		case <-finished:
		case <-exited: // what the shell has started may still hold the terminal
			select {
			case <-finished:
			case <-time.After(300 * time.Millisecond):
			}
		case <-ctx.Done():
			return
		}
		wctx, stop := context.WithTimeout(ctx, 5*time.Second)
		defer stop()
		if conn.Write(wctx, websocket.MessageText, []byte("exit")) == nil {
			<-wctx.Done() // time for the page to close
		}
	}()
	go func() { // a page that went away without a word
		defer cancel()
		for {
			select {
			case <-ctx.Done():
				return
			case <-time.After(20 * time.Second):
			}
			pctx, stop := context.WithTimeout(ctx, 20*time.Second)
			err := conn.Ping(pctx)
			stop()
			if err != nil {
				return
			}
		}
	}()

	for {
		_, msg, err := conn.Read(ctx)
		if err != nil {
			return
		}
		if len(msg) == 0 {
			continue
		}
		data := msg[1:]
		switch {
		case msg[0] == input:
			if _, err := tty.Write(data); err != nil {
				return
			}
		case msg[0] == resize && len(data) == 4:
			cols, rows := binary.BigEndian.Uint16(data), binary.BigEndian.Uint16(data[2:])
			if cols > 0 && rows > 0 {
				setSize(tty, cols, rows)
			}
		case msg[0] == ack && len(data) == 4:
			behind.add(-int(binary.BigEndian.Uint32(data)))
		}
	}
}

// output sends what the shell writes until it ends.
func output(ctx context.Context, conn *auth.Socket, tty *os.File, behind *lag) {
	buf := make([]byte, 32<<10)
	for behind.wait(ctx) {
		n, err := tty.Read(buf)
		if n > 0 {
			behind.add(n)
			wctx, stop := context.WithTimeout(ctx, 30*time.Second)
			werr := conn.Write(wctx, websocket.MessageBinary, buf[:n])
			stop()
			if werr != nil {
				return
			}
		}
		if err != nil {
			return
		}
	}
}

// Routes adds the HTTP API.
func (t *Terminals) Routes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/terminal", t.serve)
}
