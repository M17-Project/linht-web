package logbook

import (
	"bytes"
	"encoding/csv"
	"strings"
	"testing"
	"time"
)

func f(v float64) *float64 { return &v }

// made-up rows: callsigns, numbers and cells are examples, not from the air
var rows = []Row{
	{ID: 1, TS: 1800000000, Dur: 7, Mode: "M17", Freq: 433475000, Dir: "rx", Src: "N0CALL", Dst: "ALL", Text: "hello", Lat: f(52.1), Lon: f(-21.5), Kind: "voice"},
	{ID: 2, TS: 1800000010, Dur: 4, Mode: "M17", Freq: 433475000, Dir: "tx", Src: "L1GMA"},
	{ID: 3, TS: 1800000020, Dur: 3, Mode: "TETRA TMO", Freq: 433625000, Dir: "rx", Src: "1001", Dst: "9", Kind: "group", Cell: "901-99 cc 7 la 77", Bad: f(10)},
	{ID: 4, TS: 1800000030, Mode: "FT8", Freq: 432174000, Dir: "rx", Text: "L1GMA B4LLS JO92  -12 dB 1500 Hz"},
	{ID: 5, TS: 1800000040, Mode: "FT8", Freq: 432174000, Dir: "rx", Text: "CQ B4LLS JO92  -12 dB 1500 Hz"},
	{ID: 6, TS: 1800000050, Mode: "FT4", Freq: 432174000, Dir: "rx", Text: "L1GMA B4LLS/P R-05  -05 dB 900 Hz"},
	{ID: 7, TS: 1800000060, Mode: "APRS", Freq: 437825000, Dir: "rx", Src: "N0CALL-9", Text: "mobile"},
	{ID: 8, TS: 1800000070, Dur: 5, Mode: "FM", Freq: 433500000, Dir: "rx"},
	{ID: 9, TS: 1800000080, Dur: 9, Mode: "M17", Freq: 433475000, Dir: "rx", Src: "M17-XOR"},
	{ID: 10, TS: 1800000090, Dur: 6, Mode: "YSF", Freq: 433450000, Dir: "rx", Src: "B4LLS", Dst: "**********"},
	{ID: 11, TS: 1800000100, Dur: 3, Mode: "D-STAR", Freq: 433450000, Dir: "rx", Src: "N0CALL/TEST", Dst: "CQCQCQ", Text: "Hello"},
	{ID: 12, TS: 1800000110, Dur: 4, Mode: "DMR", Freq: 433450000, Dir: "rx", Src: "1234567", Dst: "9", Kind: "group", Chan: "TS2 CC1"},
	{ID: 14, TS: 1800000130, Dur: 5, Mode: "DMR", Freq: 433450000, Dir: "rx", Src: "2345678", Dst: "7654321", Kind: "private", Chan: "TS1 CC1", Text: "L1NHT Tom"},
	{ID: 15, TS: 1800000140, Dur: 5, Mode: "DMR", Freq: 433450000, Dir: "rx", Src: "3456789", Dst: "9", Kind: "group", Chan: "TS2 CC1"},
	{ID: 13, TS: 1800000120, Dur: 2, Mode: "NXDN", Freq: 433450000, Dir: "rx", Src: "3001", Dst: "200"},
}

func TestADIF(t *testing.T) {
	var b bytes.Buffer
	calls := map[int64]string{1234567: "N0CALL"} // from Contacts or RadioID, 3456789 unknown
	n, err := ADIF(&b, rows, "L1GMA", calls, time.Unix(1800001000, 0))
	if err != nil {
		t.Fatal(err)
	}
	out := b.String()
	// the M17, YSF and D-STAR calls, the FT8 and FT4 replies to the own call,
	// DMR with a callsign from the list or the alias: no TETRA, APRS, FM
	// squelch, own transmission, CQ of another station, reflector, NXDN, DMR
	// whose callsign is not known
	if n != 7 || strings.Count(out, "<EOR>") != 7 {
		t.Fatalf("%d records:\n%s", n, out)
	}
	for _, want := range []string{
		"<ADIF_VER:5>3.1.4 ", "<EOH>",
		"<CALL:6>N0CALL <QSO_DATE:8>20270115 <TIME_ON:6>080000 <QSO_DATE_OFF:8>20270115 <TIME_OFF:6>080007 <BAND:4>70cm <FREQ:10>433.475000 " +
			"<MODE:12>DIGITALVOICE <SUBMODE:3>M17 <LAT:11>N052 06.000 <LON:11>W021 30.000 <STATION_CALLSIGN:5>L1GMA <COMMENT:5>hello <EOR>",
		"<CALL:5>B4LLS <QSO_DATE:8>20270115 <TIME_ON:6>080030 <BAND:4>70cm <FREQ:10>432.174000 <MODE:3>FT8 <RST_RCVD:3>-12 <GRIDSQUARE:4>JO92 ",
		"<CALL:7>B4LLS/P ", "<MODE:4>MFSK <SUBMODE:3>FT4 <RST_RCVD:3>-05 <STATION",
		"<CALL:5>B4LLS <QSO_DATE:8>20270115 <TIME_ON:6>080130 <QSO_DATE_OFF:8>20270115 <TIME_OFF:6>080136 <BAND:4>70cm <FREQ:10>433.450000 <MODE:12>DIGITALVOICE <SUBMODE:4>C4FM ",
		"<CALL:6>N0CALL <QSO_DATE:8>20270115 <TIME_ON:6>080150 <QSO_DATE_OFF:8>20270115 <TIME_OFF:6>080154 <BAND:4>70cm <FREQ:10>433.450000 <MODE:12>DIGITALVOICE <SUBMODE:3>DMR <STATION_CALLSIGN:5>L1GMA <COMMENT:27>DMR ID 1234567 TS2 CC1 TG 9 <EOR>",
		"<CALL:5>L1NHT ", "<SUBMODE:3>DMR <STATION_CALLSIGN:5>L1GMA <COMMENT:43>DMR ID 2345678 TS1 CC1 to 7654321 L1NHT Tom <EOR>",
		"<CALL:6>N0CALL <QSO_DATE:8>20270115 <TIME_ON:6>080140 <QSO_DATE_OFF:8>20270115 <TIME_OFF:6>080143 <BAND:4>70cm <FREQ:10>433.450000 <MODE:12>DIGITALVOICE <SUBMODE:5>DSTAR <STATION_CALLSIGN:5>L1GMA <COMMENT:10>TEST Hello ",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in\n%s", want, out)
		}
	}
	if strings.Contains(out, "1001") || strings.Contains(out, "APRS") || strings.Contains(out, "M17-XOR") || strings.Contains(out, "3456789") || strings.Contains(out, "3001") {
		t.Error("a row that is no amateur contact:\n" + out)
	}
	// without an own callsign the FT8 replies are not known as such
	if n, _ := ADIF(&bytes.Buffer{}, rows, "", nil, time.Now()); n != 4 { // M17, YSF, D-STAR, DMR by its alias
		t.Error("without a callsign", n, "records")
	}
}

func TestCSV(t *testing.T) {
	var b bytes.Buffer
	if err := CSV(&b, rows); err != nil {
		t.Fatal(err)
	}
	lines, err := csv.NewReader(&b).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	if len(lines) != len(rows)+1 || len(lines[0]) != 16 {
		t.Fatalf("%d lines of %d columns", len(lines), len(lines[0]))
	}
	if got := strings.Join(lines[1], "|"); got != "2027-01-15T08:00:00Z|7|M17|433475000|rx|N0CALL|ALL|hello|52.10000|-21.50000||voice||||" {
		t.Error("M17 row:", got)
	}
	if got := strings.Join(lines[3], "|"); got != "2027-01-15T08:00:20Z|3|TETRA TMO|433625000|rx|1001|9|||||group||901-99 cc 7 la 77||10.0" {
		t.Error("TETRA row:", got)
	}
}

func TestFilter(t *testing.T) {
	got := filter{mode: "FT8", q: "o'brien x", from: 100, to: 200}.where()
	for _, want := range []string{"mode = 'FT8'", "ts >= 100", "ts < 200", "lower('o''brien')) > 0", "lower('x')) > 0"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in %s", want, got)
		}
	}
	if got := (filter{}).where(); got != "1" {
		t.Error("no filter:", got)
	}
}
