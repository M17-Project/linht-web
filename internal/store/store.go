// Package store keeps lists of the radio in SQLite files, as linht-menu does.
// It uses the program sqlite3 of the system: the Go drivers need a C compiler
// or are several times the size of linht-web.
package store

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"linht-web/internal/web"
)

// DB is a database file. It is made with the first change.
type DB struct {
	Path   string
	Schema string // statements that make what is missing
}

// SQL puts values in the place of the question marks of a statement: strings,
// integers, *int64 (nil is NULL) and lists of integers. An empty string is
// NULL. The statement itself must have no other question marks.
func SQL(text string, args ...any) string {
	parts := strings.Split(text, "?")
	if len(parts) != len(args)+1 {
		panic(fmt.Sprintf("%d values for %q", len(args), text))
	}
	var b strings.Builder
	for i, part := range parts {
		b.WriteString(part)
		if i < len(args) {
			b.WriteString(literal(args[i]))
		}
	}
	return b.String()
}

func literal(v any) string {
	switch v := v.(type) {
	case string:
		if v == "" {
			return "NULL"
		}
		return "'" + strings.ReplaceAll(strings.ReplaceAll(v, "\x00", ""), "'", "''") + "'"
	case int:
		return strconv.Itoa(v)
	case int64:
		return strconv.FormatInt(v, 10)
	case *int64:
		if v == nil {
			return "NULL"
		}
		return strconv.FormatInt(*v, 10)
	case []int64:
		s := make([]string, len(v))
		for i, n := range v {
			s[i] = strconv.FormatInt(n, 10)
		}
		return strings.Join(s, ",")
	}
	panic(fmt.Sprintf("no SQL for %T", v))
}

func command(ctx context.Context, path string, args ...string) *exec.Cmd {
	// -safe: only this file, and nothing else of the system
	return exec.CommandContext(ctx, "sqlite3", append(append([]string{"-batch", "-safe", "-bail", "-json", "-cmd", ".timeout 4000"}, args...), path)...)
}

func problem(path string, err error, stderr string) error {
	if errors.Is(err, exec.ErrNotFound) {
		return web.Errorf(http.StatusNotImplemented, "The program sqlite3 is missing on the radio")
	}
	return fmt.Errorf("%s: %w: %s", filepath.Base(path), err, strings.TrimSpace(stderr))
}

// run runs statements, of which only one may return rows. They go to rows, a
// pointer to a list, or nowhere if it is nil.
func (d *DB) run(ctx context.Context, rows any, sql string, args ...string) error {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	cmd := command(ctx, d.Path, args...)
	var out, stderr bytes.Buffer
	cmd.Stdin, cmd.Stdout, cmd.Stderr = strings.NewReader(sql), &out, &stderr
	if err := cmd.Run(); err != nil {
		return problem(d.Path, err, stderr.String())
	}
	if rows == nil || len(bytes.TrimSpace(out.Bytes())) == 0 {
		return nil
	}
	if err := json.Unmarshal(out.Bytes(), rows); err != nil {
		return fmt.Errorf("%s: %w", filepath.Base(d.Path), err)
	}
	return nil
}

// Read gets rows. A file that is not there has none.
func (d *DB) Read(ctx context.Context, rows any, sql string) error {
	if info, err := os.Stat(d.Path); errors.Is(err, fs.ErrNotExist) || err == nil && info.Size() == 0 {
		return nil
	}
	return d.run(ctx, rows, sql+";\n", "-readonly")
}

// Write makes changes, all of them or none. It is not given up when the
// browser is gone.
func (d *DB) Write(ctx context.Context, rows any, sql string) error {
	if err := os.MkdirAll(filepath.Dir(d.Path), 0o755); err != nil {
		return err
	}
	return d.run(context.WithoutCancel(ctx), rows, "BEGIN IMMEDIATE;\n"+d.Schema+"\n"+sql+";\nCOMMIT;\n")
}

// Replace makes the file anew from the statements that fill writes, and puts
// it in the place of the old one when all went well. Who reads the old one
// meanwhile is not disturbed. Only one Replace may run at a time.
func (d *DB) Replace(ctx context.Context, fill func(w io.Writer) error) error {
	if err := os.MkdirAll(filepath.Dir(d.Path), 0o755); err != nil {
		return err
	}
	tmp := d.Path + ".new"
	os.Remove(tmp) // left when the power went off
	defer os.Remove(tmp)
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd := command(ctx, tmp)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	in, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return problem(d.Path, err, "")
	}
	_, err = io.WriteString(in, "PRAGMA journal_mode=OFF; PRAGMA synchronous=OFF;\nBEGIN;\n"+d.Schema+"\n")
	if err == nil {
		err = fill(in)
	}
	if err != nil {
		cancel()
		in.Close()
		if werr := cmd.Wait(); stderr.Len() > 0 { // it ended by itself, which is why fill failed
			return problem(d.Path, werr, stderr.String())
		}
		return err
	}
	_, err = io.WriteString(in, "COMMIT;\n")
	in.Close()
	if werr := cmd.Wait(); werr != nil || err != nil {
		return problem(d.Path, errors.Join(werr, err), stderr.String())
	}
	f, err := os.Open(tmp)
	if err != nil {
		return err
	}
	err = errors.Join(f.Chmod(0o644), f.Sync())
	f.Close()
	if err != nil {
		return err
	}
	if err := os.Rename(tmp, d.Path); err != nil {
		return err
	}
	if dir, err := os.Open(filepath.Dir(d.Path)); err == nil {
		dir.Sync()
		dir.Close()
	}
	return nil
}

// Exists tells whether an error is that of a row that must be unique.
func Exists(err error) bool {
	return err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed")
}
