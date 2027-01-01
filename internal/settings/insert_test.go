package settings

import (
	"strings"
	"testing"
)

const small = `#Settings of the test
settings:
  callsign: "L1NHT"             #up to 9 characters
  fm:
    squelch: 3                  #0-9
  noise_reduction:
    nr_fm: both                 #off, rx (what is received), tx (microphone), both

#TETRA network and group
tetra:
  mcc: 260                      #Mobile Country Code
`

func TestInsertIntoBlock(t *testing.T) {
	out, err := insert([]byte(small), "settings.noise_reduction.nr_ssb", "rx", "#off, rx, tx, both")
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Replace(small, "both\n\n#TETRA", "both\n    nr_ssb: rx                  #off, rx, tx, both\n\n#TETRA", 1)
	if string(out) != want {
		t.Errorf("got\n%s\nwant\n%s", out, want)
	}
}

func TestInsertNewBlock(t *testing.T) {
	src := strings.Replace(small, "  noise_reduction:\n    nr_fm: both                 #off, rx (what is received), tx (microphone), both\n", "", 1)
	out, err := insert([]byte(src), "settings.noise_reduction.nr_rade", "tx", "#off, tx")
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Replace(src, "#0-9\n\n#TETRA", "#0-9\n  noise_reduction:\n    nr_rade: tx                 #off, tx\n\n#TETRA", 1)
	if string(out) != want {
		t.Errorf("got\n%s\nwant\n%s", out, want)
	}
	if _, err := insert(out, "settings.noise_reduction.nr_rade", "off", ""); err == nil {
		t.Error("a second time: no error")
	}
}

// The page shows a missing setting with its default, a change adds it, and
// nothing else in the file changes.
func TestApplyAdds(t *testing.T) {
	out, conflicts, invalid, err := apply([]byte(small), []Change{
		{"settings.noise_reduction.nr_ssb", "off", "both"},
		{"settings.noise_reduction.nr_m17", "off", "tx"},
		{"settings.fm.squelch", "3", "4"},
	})
	if err != nil || conflicts != nil || invalid != nil {
		t.Fatalf("%v %v %v", conflicts, invalid, err)
	}
	for _, line := range []string{"    nr_ssb: both                #off, rx, tx, both\n", "    nr_m17: tx                  #off, tx\n", "    squelch: 4                  #0-9\n"} {
		if !strings.Contains(string(out), line) {
			t.Errorf("no %q in\n%s", line, out)
		}
	}
	if !strings.HasSuffix(string(out), "#TETRA network and group\ntetra:\n  mcc: 260                      #Mobile Country Code\n") {
		t.Errorf("the rest changed:\n%s", out)
	}
	// the page had another value than the default: the file changed meanwhile
	_, conflicts, _, _ = apply([]byte(small), []Change{{"settings.noise_reduction.nr_ssb", "rx", "both"}})
	if len(conflicts) != 1 {
		t.Errorf("a wrong old value: %v", conflicts)
	}
	_, _, invalid, _ = apply([]byte(small), []Change{{"settings.noise_reduction.nr_m17", "off", "both"}})
	if len(invalid) != 1 {
		t.Errorf("a value M17 does not have: %v", invalid)
	}
}

func TestListShowsMissing(t *testing.T) {
	list, _ := parse([]byte(small))
	missing := map[string]bool{}
	for _, f := range Fields {
		if f.Default != "" && find(list, f.Path) == nil {
			missing[f.Path] = true
		}
	}
	for _, p := range []string{"settings.noise_reduction.nr_ssb", "settings.noise_reduction.nr_rade", "settings.fm.bw", "tetra.fargan"} {
		if !missing[p] {
			t.Errorf("%s is not shown as missing", p)
		}
	}
	for _, p := range []string{"settings.noise_reduction.nr_fm", "settings.fm.squelch"} {
		if missing[p] {
			t.Errorf("%s is in the file, not missing", p)
		}
	}
}
