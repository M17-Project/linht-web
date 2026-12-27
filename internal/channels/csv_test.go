package channels

import (
	"bytes"
	"encoding/csv"
	"strings"
	"testing"

	"linht-web/internal/store"
)

func read(t *testing.T, text string, line func(*store.Table) (Channel, error)) []Channel {
	t.Helper()
	table, err := store.NewTable(strings.NewReader(text))
	if err != nil {
		t.Fatal(err)
	}
	var list []Channel
	for table.Next() == nil {
		c, err := line(table)
		if err != nil {
			t.Fatalf("line %d: %v", table.Line, err)
		}
		if p := c.check(); p != nil {
			t.Fatalf("line %d: %v", table.Line, p)
		}
		list = append(list, c)
	}
	return list
}

func text(lines [][]string) string {
	var b bytes.Buffer
	csv.NewWriter(&b).WriteAll(lines)
	return b.String()
}

func tx(hz int64) *int64 { return &hz }

func show(c Channel) string { return text(own([]Channel{c})) }

func TestRoundTrip(t *testing.T) {
	list := []Channel{
		{Group: "Vienna", Name: "OE1XUU", Mode: "fm", Rx: 438_950_000, Tx: tx(431_350_000), Extra: map[string]string{"bw": "12.5", "rx_tone": "off", "tx_tone": "162.2"}},
		{Name: "TSQL", Mode: "fm", Rx: 433_500_000, Extra: map[string]string{"bw": "25", "rx_tone": "88.5", "tx_tone": "88.5", "tx_power": "0.5"}},
		{Name: "DCS", Mode: "fm", Rx: 433_512_500, Tx: tx(0), Extra: map[string]string{"bw": "25", "rx_tone": "D114I", "tx_tone": "D114N"}},
		{Name: "Cross", Mode: "fm", Rx: 433_525_000, Extra: map[string]string{"bw": "25", "rx_tone": "D754N", "tx_tone": "67.0"}},
		{Name: "Cross 2", Mode: "fm", Rx: 433_525_000, Extra: map[string]string{"bw": "25", "rx_tone": "D023N", "tx_tone": "D025I"}},
		{Name: "RX tone", Mode: "fm", Rx: 433_525_000, Tx: tx(441_125_000), Extra: map[string]string{"bw": "12.5", "rx_tone": "254.1", "tx_tone": "off"}},
		{Name: "Air, \"quoted\"", Mode: "am", Rx: 400_000_000, Extra: map[string]string{}},
		{Name: "Ünï", Mode: "usb", Rx: 432_200_000, Extra: map[string]string{}},
		{Group: "M17", Name: "Reflector", Mode: "m17", Rx: 433_475_000, Extra: map[string]string{"dst": "M17-M17 C", "can": "15", "meta": "GNSS", "tx_power": "5"}},
		{Name: "TMO", Mode: "tetra", Rx: 433_625_000, Extra: map[string]string{"mcc": "901", "mnc": "16383", "colour_code": "1", "gssi": "1000", "timeslot": "2"}},
	}
	for i := range list {
		if p := list[i].check(); p != nil {
			t.Fatal(list[i].Name, p)
		}
	}
	for i, c := range read(t, text(own(list)), ownLine) {
		if show(c) != show(list[i]) {
			t.Errorf("own format: got %s want %s", show(c), show(list[i]))
		}
	}
	for i, c := range read(t, text(chirp(list)), chirpLine) { // the first 8
		want := list[i]
		want.Group = ""
		if want.Mode == "fm" { // the power of other radios is not taken
			want.Extra = map[string]string{"bw": want.Extra["bw"], "rx_tone": want.Extra["rx_tone"], "tx_tone": want.Extra["tx_tone"]}
		}
		if show(c) != show(want) {
			t.Errorf("CHIRP: got %s want %s", show(c), show(want))
		}
	}
	if n := len(chirp(list)); n != 9 {
		t.Errorf("the CHIRP file has %d lines", n)
	}
}

// The files of CHIRP itself, also older ones without the last columns.
func TestChirpFiles(t *testing.T) {
	list := read(t, `Location,Name,Frequency,Duplex,Offset,Tone,rToneFreq,cToneFreq,DtcsCode,DtcsPolarity,Mode,TStep,Skip,Comment,URCALL,RPT1CALL,RPT2CALL
1,OE3XPA,438.800000,-,7.600000,Tone,162.2,88.5,023,NN,FM,12.50,,Kaiserkogel,,,
2,,433.500000,,0.600000,,88.5,88.5,023,NN,NFM,5.00,S,,,,
3,SPLIT,439.000000,split,430.000000,DTCS,88.5,88.5,23,RN,FM,5.00,,,,,
`, chirpLine)
	want := []string{
		",OE3XPA,fm,438.8,431.2,25,,off,162.2,",
		",CH 2,fm,433.5,,12.5,,off,off,",
		",SPLIT,fm,439,430,25,,D023N,D023I,",
	}
	for i, w := range want {
		if got := strings.Split(show(list[i]), "\n")[1]; !strings.HasPrefix(got, w) {
			t.Errorf("got %s want %s", got, w)
		}
	}
}

func TestSpreadsheet(t *testing.T) {
	list := read(t, "\ufeffName;Group;Mode;RX_MHz;TX_MHz;bw\r\nA;;fm;438,95;431,35;12,5\r\n", ownLine)
	if len(list) != 1 || list[0].Rx != 438_950_000 || *list[0].Tx != 431_350_000 || list[0].Extra["bw"] != "12.5" {
		t.Errorf("got %+v", list)
	}
	s, err := store.Text(strings.NewReader("Caf\xe9"), 100)
	if s != "Café" || err != nil {
		t.Error(s, err)
	}
}

func TestCheck(t *testing.T) {
	ok := Channel{Name: "A", Mode: "fm", Rx: 433_500_000}
	for path, change := range map[string]func(*Channel){
		"name":     func(c *Channel) { c.Name = " " },
		"group":    func(c *Channel) { c.Group = strings.Repeat("x", 21) },
		"rx_freq":  func(c *Channel) { c.Rx = 145_500_000 },
		"tx_freq":  func(c *Channel) { c.Tx = tx(145_500_000) },
		"mode":     func(c *Channel) { c.Mode = "p25" },
		"rx_tone":  func(c *Channel) { c.Extra = map[string]string{"rx_tone": "D162X"} },
		"tx_tone":  func(c *Channel) { c.Extra = map[string]string{"tx_tone": "D163N"} }, // no standard code
		"tx_power": func(c *Channel) { c.Mode, c.Extra = "usb", map[string]string{"tx_power": "5"} },
		"high_cut": func(c *Channel) { c.Mode, c.Extra = "am", map[string]string{"low_cut": "300", "high_cut": "450"} },
		"can":      func(c *Channel) { c.Mode, c.Extra = "m17", map[string]string{"can": "16"} },
		"sub":      func(c *Channel) { c.Mode, c.Extra = "ft8", map[string]string{"sub": "jt65"} },
	} {
		c := ok
		change(&c)
		if list := c.check(); len(list) == 0 || list[0].Path != path {
			t.Errorf("%s: got %v", path, list)
		}
	}
}

func TestReceiveOnlyModes(t *testing.T) {
	// RS41, FT8, APRS and the digital voice modes only receive: a TX frequency goes
	for _, m := range []string{"rs41", "ft8", "aprs", "dmr", "ysf", "dstar", "nxdn", "dpmr"} {
		c := Channel{Name: "A", Mode: m, Rx: 403_000_000, Tx: tx(433_000_000)}
		if list := c.check(); len(list) != 0 || c.Tx != nil {
			t.Errorf("%s: %v, tx %v", m, list, c.Tx)
		}
	}
	// FT8 keeps its submode
	c := Channel{Name: "W", Mode: "ft8", Rx: 432_300_000, Extra: map[string]string{"sub": "wspr"}}
	if list := c.check(); len(list) != 0 || c.Extra["sub"] != "wspr" {
		t.Errorf("ft8 wspr: %v %v", list, c.Extra)
	}
	// the receiver goes down to 356 MHz (TETRA networks at 380 to 400 MHz), not below
	c = Channel{Name: "T", Mode: "tetra", Rx: 380_012_500}
	if list := c.check(); len(list) != 0 {
		t.Errorf("380 MHz: %v", list)
	}
	c = Channel{Name: "L", Mode: "fm", Rx: 355_000_000}
	if list := c.check(); len(list) == 0 || list[0].Path != "rx_freq" {
		t.Errorf("355 MHz: %v", list)
	}
}
