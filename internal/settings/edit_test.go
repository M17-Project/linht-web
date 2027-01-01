package settings

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"linht-web/internal/web"
)

func sample(t *testing.T) []byte {
	t.Helper()
	data, err := os.ReadFile("testdata/settings.yaml")
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// diff returns the lines that differ.
func diff(a, b []byte) (out []string) {
	x, y := strings.Split(string(a), "\n"), strings.Split(string(b), "\n")
	if len(x) != len(y) {
		return []string{"another number of lines"}
	}
	for i := range x {
		if x[i] != y[i] {
			out = append(out, y[i])
		}
	}
	return
}

func TestEveryFieldIsWritable(t *testing.T) {
	data := sample(t)
	list, err := parse(data)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range list {
		if f := byPath[e.path]; f != nil && f.ReadOnly {
			continue // TestMeasured
		}
		value := e.value() + "1"
		switch kind(&e, byPath[e.path]) {
		case "bool":
			value = map[string]string{"true": "false", "false": "true"}[e.value()]
		case "int", "number":
			value = "2"
			if strings.HasSuffix(e.path, "_freq") {
				value = "435000000"
			} else if strings.Contains(e.path, "mix_gain") {
				value = "-9.5"
			} else if strings.HasSuffix(e.path, "cut") {
				value = "1000"
			} else if strings.HasSuffix(e.path, ".bw") {
				value = "25000"
			} else if strings.HasSuffix(e.path, "_dc") || strings.HasSuffix(e.path, "iq_bal") {
				value = "-0.25"
			}
		case "choice":
			for _, o := range byPath[e.path].Options {
				if !same(o.Value, e.value()) {
					value = o.Value
				}
			}
		default:
			if strings.HasSuffix(e.path, "x_tone") {
				value = "D023N"
			} else if strings.HasSuffix(e.path, "locator") {
				value = "JN88EF"
			}
		}
		out, conflicts, invalid, err := apply(data, []Change{{e.path, e.value(), value}})
		if err != nil || conflicts != nil || invalid != nil {
			t.Errorf("%s = %q: %v %v %v", e.path, value, conflicts, invalid, err)
			continue
		}
		d := diff(data, out)
		if same(value, e.value()) && len(d) == 0 {
			continue
		}
		if len(d) != 1 {
			t.Errorf("%s: %d lines changed: %q", e.path, len(d), d)
		}
	}
}

func TestLinesStayAsTheyAre(t *testing.T) {
	data := sample(t)
	for _, c := range []struct{ path, old, value, line string }{
		{"settings.callsign", "L1NHT", "OE1XYZ", `  callsign: "OE1XYZ"            #station callsign, for all modes, up to 9 characters`},
		{"settings.callsign", "L1NHT", `A"\#: `, `  callsign: "A\"\\#: "          #station callsign, for all modes, up to 9 characters`},
		{"settings.timezone", "2.0", "1", `  timezone: 1.0                 #UTC-referenced timezone offset`},
		{"settings.fm.tx_power", "5", "0.5", `    tx_power: 0.5               #TX power level, W: 0.1 0.2 0.5 1 2 5 (5: about 4.5)`},
		{"settings.fm.tx_tone", "162.2", "off", `    tx_tone: "off"              #off, CTCSS Hz (88.5), DCS (D023N, D023I)`},
		{"tetra.tx_power", "0.1", "2", `  tx_power: 2.0                 #TX power level: 0.1 0.2 0.5 1 2 (2: 1.2 W)`},
		{"settings.keyboard.timeout", "10", "30", `    timeout: 30                 #seconds before auto-off`},
		{"settings.noise_reduction.nr_fm", "rx", "both", `    nr_fm: both                 #off, rx (what is received), tx (microphone), both`},
		{"channels.vfo_0.extra.encr_key", "", "0123", `      encr_key: "0123"`},
		{"channels.vfo_1.extra.dst", "", "OE1XYZ", `      dst: 'OE1XYZ'             #M17 destination`},
		{"channels.vfo_1.extra.ctcss_tone", "127.3", "", `      ctcss_tone: null          #frequency in Hz or null if disabled`},
		{"channels.vfo_0.rx_freq", "433475000", "438512500", `    rx_freq: 438512500          #Hz`},
	} {
		out, conflicts, invalid, err := apply(data, []Change{{c.path, c.old, c.value}})
		if err != nil || conflicts != nil || invalid != nil {
			t.Errorf("%s: %v %v %v", c.path, conflicts, invalid, err)
			continue
		}
		if d := diff(data, out); len(d) != 1 || d[0] != c.line {
			t.Errorf("%s:\n got %q\nwant %q", c.path, d, c.line)
		}
	}
}

func TestOddFiles(t *testing.T) {
	for _, c := range []struct{ name, in, path, old, value, out string }{
		{"nothing after the key", "a:\nb: 1\n", "a", "", "x", "a: \"x\"\nb: 1\n"},
		{"list", "a: [1, 2.5, x] # c\n", "a.1", "2.5", "3", "a: [1, 3.0, x] # c\n"},
		{"last line without end", "a: 1", "a", "1", "2", "a: 2"},
		{"not only ASCII", "ä: \"ü\"   # é\n", "ä", "ü", "öö", "ä: \"öö\"  # é\n"},
		{"quote in single quotes", "a: 'it''s'\n", "a", "it's", "o'k", "a: 'o''k'\n"},
		{"plain text that needs quotes", "a: rx\n", "a", "rx", "a: b", "a: \"a: b\"\n"},
		{"text that looks like a number", "a: rx\n", "a", "rx", "12", "a: \"12\"\n"},
		{"Windows line ends", "a: 1\r\nb: 2\r\n", "a", "1", "3", "a: 3\r\nb: 2\r\n"},
	} {
		out, conflicts, invalid, err := apply([]byte(c.in), []Change{{c.path, c.old, c.value}})
		if err != nil || conflicts != nil || invalid != nil || string(out) != c.out {
			t.Errorf("%s: got %q, want %q (%v %v %v)", c.name, out, c.out, conflicts, invalid, err)
		}
	}
	// what cannot be changed in one line is refused, not damaged
	for _, in := range []string{"a: |\n  x\n  y\n", "a: \"x\n  y\"\n", "a: x\n  y\n"} {
		list, _ := parse([]byte(in))
		if _, _, invalid, err := apply([]byte(in), []Change{{"a", list[0].value(), "z"}}); invalid == nil && err == nil {
			t.Errorf("%q was changed", in)
		}
	}
}

func TestInvalidValues(t *testing.T) {
	data := sample(t)
	for path, values := range map[string][]string{
		"settings.callsign":         {"TOOLONGCALL", "A\nB", "A\x00"},
		"settings.fm.squelch":       {"10", "-1", "1.5", "", "x", "0x1", "1_0", "NaN"},
		"settings.timezone":         {"15", "Inf"},
		"settings.fm.tx_power":      {"4", ""},
		"tetra.tx_power":            {"5", "1.2"},
		"settings.ssb.tx_power":     {"5"},
		"settings.keyboard.timeout": {"20", "3600"},
		"settings.fm.rx_tone":       {"999999", "D999N", ""},
		"settings.gnss.enabled":     {"yes", "1", ""},
		"settings.qth.locator":      {"XX", "ZZ00"},
		"settings.ssb.low_cut":      {"2900"},
		"channels.vfo_0.rx_freq":    {"355999999", "512000000", "433475000.5"}, // 356 MHz to the register top
		"settings.no_such_setting":  {"1"},
	} {
		for _, v := range values {
			old := ""
			list, _ := parse(data)
			if e := find(list, path); e != nil {
				old = e.value()
			}
			if out, _, invalid, err := apply(data, []Change{{path, old, v}}); err != nil || len(invalid) != 1 || out != nil {
				t.Errorf("%s = %q was not refused: %v %v", path, v, invalid, err)
			}
		}
	}
}

func TestConflict(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.yaml")
	os.WriteFile(path, sample(t), 0o640)
	s := &Store{Path: path}

	// the radio changes the squelch while the page is open
	radio := strings.Replace(string(sample(t)), "squelch: 0 ", "squelch: 4 ", 1)
	os.WriteFile(path, []byte(radio), 0o640)

	err := s.save([]Change{{"settings.fm.squelch", "0", "2"}, {"settings.callsign", "L1NHT", "OE1XYZ"}})
	var e *web.Err
	if !errors.As(err, &e) || e.Code != http.StatusConflict {
		t.Fatalf("no conflict: %v", err)
	}
	if now, _ := os.ReadFile(path); string(now) != radio {
		t.Fatal("the file was changed")
	}
	// another setting can be saved, and the one of the radio stays
	if err := s.save([]Change{{"settings.callsign", "L1NHT", "OE1XYZ"}}); err != nil {
		t.Fatal(err)
	}
	if s.Get("settings.callsign") != "OE1XYZ" || s.Get("settings.fm.squelch") != "4" {
		t.Fatal("wrong values after saving")
	}
	if info, _ := os.Stat(path); info.Mode().Perm() != 0o640 {
		t.Fatalf("mode is %v", info.Mode())
	}
	if items, _ := os.ReadDir(filepath.Dir(path)); len(items) != 1 {
		t.Fatalf("something was left: %v", items)
	}
}

// Two writers that both do it right lose nothing.
func TestTwoWriters(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.yaml")
	os.WriteFile(path, sample(t), 0o644)
	a, b := &Store{Path: path}, &Store{Path: path}
	var wg sync.WaitGroup
	for _, w := range []struct {
		s    *Store
		path string
	}{{a, "settings.keyboard.brightness"}, {b, "settings.display.brightness"}} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 30; i++ {
				old := w.s.Get(w.path)
				value := "64" // steps of both brightness lists
				if old == "64" {
					value = "128"
				}
				if err := w.s.save([]Change{{w.path, old, value}}); err != nil {
					var e *web.Err
					if !errors.As(err, &e) || e.Code != http.StatusConflict {
						t.Error(err)
					}
				}
			}
		}()
	}
	wg.Wait()
	if _, err := a.list(); err != nil {
		t.Error(err)
	}
	if d := diff(sample(t), must(os.ReadFile(path))); len(d) != 2 {
		t.Errorf("%d lines changed: %q", len(d), d)
	}
}

func must(b []byte, err error) []byte {
	if err != nil {
		panic(err)
	}
	return b
}

// What the radio measured, and what nothing reads, the page does not change.
func TestMeasured(t *testing.T) {
	data, err := os.ReadFile("testdata/settings.yaml")
	if err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]string{
		"settings.rf.i_dc":       "measured by the radio",
		"settings.rf.calibrated": "measured by the radio",
		"settings.rf.bias_t":     "not used",
		"settings.rf.dpd_0":      "not used",
	} {
		e := find(mustParse(t, data), path)
		if e == nil {
			t.Fatalf("%s is not in the test file", path)
		}
		_, _, invalid, err := apply(data, []Change{{path, e.value(), "1"}})
		if err != nil || len(invalid) != 1 || !strings.Contains(invalid[0].Error, want) {
			t.Errorf("%s: %v %v", path, invalid, err)
		}
	}
	// the frequency correction may be set by hand
	e := find(mustParse(t, data), "settings.rf.freq_corr")
	if _, _, invalid, err := apply(data, []Change{{e.path, e.value(), "-0.5"}}); err != nil || invalid != nil {
		t.Errorf("freq_corr: %v %v", invalid, err)
	}
}

func mustParse(t *testing.T, data []byte) []entry {
	t.Helper()
	list, err := parse(data)
	if err != nil {
		t.Fatal(err)
	}
	return list
}
