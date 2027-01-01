package settings

import "testing"

// A default must be a value the field takes: the page shows it as such and
// the server writes it back unchanged.
func TestDefaults(t *testing.T) {
	for _, f := range Fields {
		if f.Default == "" {
			continue
		}
		if msg := check(&entry{path: f.Path}, &f, f.Default); msg != "" {
			t.Errorf("%s: default %q: %s", f.Path, f.Default, msg)
		}
	}
}
