package files

import (
	"os"
	"path/filepath"
	"testing"
)

// Only the check is called here. Nothing is deleted.
func TestGuarded(t *testing.T) {
	for _, p := range []string{"/", "/usr", "/etc", "/proc", "/dev"} {
		if guarded(p) == nil {
			t.Errorf("%s is not protected", p)
		}
	}
	dir := t.TempDir()
	file := filepath.Join(dir, "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{file, filepath.Join(dir, "not-there")} {
		if err := guarded(p); err != nil {
			t.Errorf("%s: %v", p, err)
		}
	}
}

func TestClean(t *testing.T) {
	for in, want := range map[string]string{"/usr/../usr": "/usr", "/a//b/": "/a/b", "/..": "/", "/../../etc": "/etc"} {
		if got, err := clean(in); err != nil || got != want {
			t.Errorf("%s is %s, want %s (%v)", in, got, want, err)
		}
	}
	for _, in := range []string{"", "etc", "./etc", "/a\x00b"} {
		if _, err := clean(in); err == nil {
			t.Errorf("%q is allowed", in)
		}
	}
}
