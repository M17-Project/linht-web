package settings

import (
	"fmt"
	"strconv"
	"strings"
)

// Field describes a setting the page has a control for. Keys of the file that
// are not listed here are shown under "Advanced" as they are.
type Field struct {
	Path    string   `json:"path"`
	Section string   `json:"section"`
	Group   string   `json:"group,omitempty"`
	Label   string   `json:"label"`
	Type    string   `json:"type"` // bool, int, number, text, choice, secret, table or hidden
	Unit    string   `json:"unit,omitempty"`
	Scale   float64  `json:"scale,omitempty"` // shown = stored / scale
	Min     *float64 `json:"min,omitempty"`
	Max     *float64 `json:"max,omitempty"`
	Step    float64  `json:"step,omitempty"`
	MaxLen  int      `json:"maxlen,omitempty"`
	Options []Option `json:"options,omitempty"`
	Help    string   `json:"help,omitempty"`
	// Measured by the radio: shown, not changed by the page
	ReadOnly bool `json:"readonly,omitempty"`
	// A table: "X:A:B,X:A:B,...", the names of the columns
	Columns []string `json:"columns,omitempty"`
	// the labels of values that are no choice but may be in the file
	Labels map[string]string `json:"labels,omitempty"`
	// What the programs use while the file does not have it: the page
	// shows it then, and adds it to the file when it is changed (insert.go)
	Default string `json:"default,omitempty"`

	null bool // empty is stored as null
}

// Option is one value of a choice.
type Option struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

// Sections in the order of the page.
var Sections = []string{"Station", "FM", "SSB", "M17", "TETRA", "DAPNET", "FART", "Noise reduction", "Display & keys",
	"Position", "RF front end", "Calibration", "VFO"}

// The standard tones: CTCSS in Hz and DCS codes.
const (
	ctcss = "67.0 69.3 71.9 74.4 77.0 79.7 82.5 85.4 88.5 91.5 94.8 97.4 100.0 103.5 107.2 110.9 " +
		"114.8 118.8 123.0 127.3 131.8 136.5 141.3 146.2 151.4 156.7 159.8 162.2 165.5 167.9 171.3 173.8 " +
		"177.3 179.9 183.5 186.2 189.9 192.8 196.6 199.5 203.5 206.5 210.7 218.1 225.7 229.1 233.6 241.8 " +
		"250.3 254.1"
	dcs = "023 025 026 031 032 036 043 047 051 053 054 065 071 072 073 074 114 115 116 122 125 131 132 134 " +
		"143 145 152 155 156 162 165 172 174 205 212 223 225 226 243 244 245 246 251 252 255 261 263 265 " +
		"266 271 274 306 311 315 325 331 332 343 346 351 356 364 365 371 411 412 413 423 431 432 445 446 " +
		"452 454 455 462 464 465 466 503 506 516 523 526 532 546 565 606 612 624 627 631 632 654 662 664 " +
		"703 712 723 731 732 734 743 754"
)

// the profiles of FART: 1-6 in 25 kHz, 7-13 in 110 kHz, 14-15 in 350 kHz
var fartProfiles = func() []Option {
	var o []Option
	for p := 1; p <= 15; p++ {
		bw := "25 kHz"
		if p >= 14 {
			bw = "350 kHz"
		} else if p >= 7 {
			bw = "110 kHz"
		}
		o = append(o, Option{Value: strconv.Itoa(p), Label: fmt.Sprintf("%d, %s", p, bw)})
	}
	return o
}()

var tones = func() []Option {
	o := []Option{{Value: "off", Label: "Off"}}
	for _, t := range strings.Fields(ctcss) {
		o = append(o, Option{Value: t, Label: t + " Hz"})
	}
	for _, kind := range []string{"N", "I"} {
		for _, c := range strings.Fields(dcs) {
			o = append(o, Option{Value: "D" + c + kind, Label: "DCS " + c + " " + kind})
		}
	}
	return o
}()

func options(pairs ...string) []Option {
	var o []Option
	for i := 0; i+1 < len(pairs); i += 2 {
		o = append(o, Option{Value: pairs[i], Label: pairs[i+1]})
	}
	return o
}

func (f Field) limits(min, max float64) Field    { f.Min, f.Max = &min, &max; return f }
func (f Field) unit(u string) Field              { f.Unit = u; return f }
func (f Field) step(s float64) Field             { f.Step = s; return f }
func (f Field) scale(s float64) Field            { f.Scale = s; return f }
func (f Field) help(h string) Field              { f.Help = h; return f }
func (f Field) group(g string) Field             { f.Group = g; return f }
func (f Field) maxLen(n int) Field               { f.MaxLen = n; return f }
func (f Field) nullable() Field                  { f.null = true; return f }
func (f Field) choice(o []Option) Field          { f.Type = "choice"; f.Options = o; return f }
func (f Field) measured() Field                  { f.ReadOnly = true; return f }
func (f Field) dflt(v string) Field              { f.Default = v; return f }
func (f Field) labels(l map[string]string) Field { f.Labels = l; return f }

// table is a measured table of Setup > Calibration
func table(group, path, label string, columns ...string) Field {
	return Field{Section: "Calibration", Group: group, Path: path, Label: label, Type: "table", ReadOnly: true, Columns: columns}
}

// hidden is a key that nothing reads any more: it is not shown, also not
// under Advanced, and may stay in old files
func hidden(path string) Field { return Field{Path: path, Type: "hidden", ReadOnly: true} }

func field(section, path, label, kind string) Field {
	return Field{Section: section, Path: path, Label: label, Type: kind}
}

var (
	power6 = options("0.1", "0.1 W", "0.2", "0.2 W", "0.5", "0.5 W", "1", "1 W", "2", "2 W", "5", "5 W")
	// TETRA: level 2 is the top of the PA's linear range, 1.2 W (as the
	// radio's menu shows it)
	powerTetra = options("0.1", "0.1 W", "0.2", "0.2 W", "0.5", "0.5 W", "1", "1 W", "2", "1.2 W")
	// SSB: the peak envelope power measured at each level (the radio's menu)
	powerSSB = options("0.1", "0.2 W PEP", "0.2", "0.4 W PEP", "0.5", "1 W PEP", "1", "2 W PEP", "2", "2.5 W PEP")
	nrBoth   = options("off", "Off", "rx", "On receive", "tx", "On transmit", "both", "On receive and transmit")
	nrMic    = options("off", "Off", "tx", "On transmit")
	// the steps of Setup in linht-menu (su_dbright, su_bright), 0 to 255 in
	// the file, in percent as the menu shows them
	lightDisplay = options("13", "5 %", "26", "10 %", "64", "25 %", "128", "50 %", "192", "75 %", "255", "100 %")
	lightKeypad  = options("32", "13 %", "64", "25 %", "128", "50 %", "192", "75 %", "255", "100 %")
	dim          = options("0", "Never", "10", "10 s", "15", "15 s", "30", "30 s", "60", "1 min", "120", "2 min", "300", "5 min")
)

// Fields is the list of all known settings. The limits are those of
// linht-menu (LinHT-utils).
var Fields = makeFields()

func makeFields() []Field {
	const s = "settings."
	f := []Field{
		field("Station", s+"callsign", "Callsign", "text").maxLen(9).help("Used by all modes, up to 9 characters"),
		field("Station", s+"dmr_id", "DMR ID", "int").limits(0, 16777215).help("0: not set"),
		field("Station", s+"tetra_issi", "TETRA ISSI", "int").limits(0, 16777215).help("0: the DMR ID is used"),
		field("Station", s+"timezone_name", "Time zone", "").choice(zones).labels(zoneLabels).dflt("Etc/UTC").
			help("A region of /usr/share/zoneinfo, the radio shows its offset"),
		// off: the offset of the area without summer time all year
		field("Station", s+"timezone_summer", "Automatically apply DST", "bool").dflt("true"),
		// the offset in hours: linht-menu keeps it, for files without a region
		field("", s+"timezone", "Time zone offset", "number").limits(-12, 14),

		field("FM", s+"fm.bw", "Bandwidth", "").choice(options("12.5", "12.5 kHz", "25", "25 kHz")).dflt("12.5"),
		field("FM", s+"fm.squelch", "Squelch", "int").limits(0, 9).help("0: open, 9: tightest").dflt("3"),
		field("FM", s+"fm.shift", "Transmit shift", "int").limits(-50e6, 50e6).unit("MHz").scale(1e6).step(0.0125).help("TX = RX + shift").dflt("0"),
		field("FM", s+"fm.rx_tone", "Receive tone", "").choice(tones).dflt("off"),
		field("FM", s+"fm.tx_tone", "Transmit tone", "").choice(tones).dflt("off"),
		field("FM", s+"fm.pre_emphasis", "Pre-emphasis", "bool").help("On transmit").dflt("true"),
		field("FM", s+"fm.de_emphasis", "De-emphasis", "bool").help("On receive").dflt("true"),
		field("FM", s+"fm.tx_power", "Transmit power", "").choice(power6).dflt("5"),
		field("FM", s+"fm.mic_gain", "Microphone gain", "int").limits(0, 24).unit("dB").dflt("12"),

		field("SSB", s+"ssb.low_cut", "Audio from", "int").limits(100, 3300).step(50).unit("Hz"),
		field("SSB", s+"ssb.high_cut", "Audio to", "int").limits(300, 3500).step(50).unit("Hz").help("At least 200 Hz above the lower edge"),
		field("SSB", s+"ssb.tx_power", "Transmit power", "").choice(powerSSB).dflt("2"),

		field("M17", s+"m17.tx_power", "Transmit power", "").choice(power6).dflt("5"),
		field("M17", s+"m17.fargan", "FARGAN", "bool").help("Neural speech decoder (receive only)").dflt("false"),

		field("TETRA", "tetra.mcc", "Country code (MCC)", "int").limits(0, 999),
		field("TETRA", "tetra.mnc", "Network code (MNC)", "int").limits(0, 16383),
		field("TETRA", "tetra.colour_code", "Colour code", "int").limits(1, 63),
		field("TETRA", "tetra.gssi", "Talkgroup (GSSI)", "int").limits(1, 16777214),
		field("TETRA", "tetra.timeslot", "Speech timeslot", "int").limits(2, 4),
		field("TETRA", "tetra.tx_power", "Transmit power", "").choice(powerTetra).dflt("2"),
		field("TETRA", "tetra.tx_cipher", "Transmit encryption", "int").limits(0, 30).dflt("0").
			help("DMO: the number of the SCK, 0 clear. May be illegal: check the local rules"),
		field("TETRA", "tetra.fargan", "FARGAN", "bool").help("Neural speech enhancer (receive only)").dflt("false"),

		// linht-menu writes these, as many of FM, SSB, M17 and TETRA, only
		// when they change on the radio: Default is its value until then
		field("Noise reduction", s+"noise_reduction.nr_fm", "FM", "").choice(nrBoth).dflt("off"),
		field("Noise reduction", s+"noise_reduction.nr_ssb", "SSB and AM", "").choice(nrBoth).dflt("off"),
		field("Noise reduction", s+"noise_reduction.nr_m17", "M17", "").choice(nrMic).dflt("off"),
		field("Noise reduction", s+"noise_reduction.nr_tetra", "TETRA", "").choice(nrMic).dflt("off"),
		field("Noise reduction", s+"noise_reduction.nr_rade", "RADE", "").choice(nrMic).dflt("off"),

		field("Display & keys", s+"display.backlight", "Light", "bool").group("Display"),
		field("Display & keys", s+"display.brightness", "Brightness", "").choice(lightDisplay).group("Display"),
		field("Display & keys", s+"display.timeout", "Turn off after", "").choice(dim).group("Display"),
		field("Display & keys", s+"display.on_rx", "On while receiving", "bool").group("Display"),
		field("Display & keys", s+"keyboard.backlight", "Light", "bool").group("Keypad").help("Goes on and off with the display"),
		field("Display & keys", s+"keyboard.brightness", "Brightness", "").choice(lightKeypad).group("Keypad"),
		field("Display & keys", s+"keyboard.timeout", "Turn off after", "").choice(dim).group("Keypad"),

		field("Position", s+"gnss.enabled", "GNSS receiver", "bool").help("Off: it stays in standby"),
		field("Position", s+"qth.locator", "Locator", "text").maxLen(8).help("4, 6 or 8 characters. Fills in latitude and longitude"),
		field("Position", s+"qth.lat", "Latitude", "number").limits(-90, 90).unit("\u00b0 N"),
		field("Position", s+"qth.lon", "Longitude", "number").limits(-180, 180).unit("\u00b0 E"),
		field("Position", s+"qth.alt", "Altitude", "number").limits(-500, 9000).unit("m"),

		field("RF front end", s+"rx_agc.enabled", "Receive AGC", "bool").help("Lowers the gains below when the signal is strong"),
		field("RF front end", "frontend.lna_gain", "LNA gain", "").choice(options("48", "48 dB", "42", "42 dB", "36", "36 dB", "24", "24 dB", "12", "12 dB", "0", "0 dB")),
		field("RF front end", "frontend.pga_gain", "PGA gain", "int").limits(0, 30).step(2).unit("dB"),
		field("RF front end", "frontend.atten_0", "Attenuator 1", "number").limits(0, 31.5).step(0.5).unit("dB"),
		field("RF front end", "frontend.atten_1", "Attenuator 2", "number").limits(0, 31.5).step(0.5).unit("dB"),
		field("RF front end", "frontend.dac_gain", "DAC gain", "").choice(options("0", "0 dB", "-3", "-3 dB", "-6", "-6 dB", "-9", "-9 dB")),
		field("RF front end", "frontend.mix_gain", "Mixer gain", "number").limits(-37.5, -7.5).step(2).unit("dB"),
		field("RF front end", "frontend.rf_sample_rate", "Sample rate", "number").limits(1, 1000).unit("kHz"),
		field("RF front end", "frontend.rf_power_out_sp", "Power set point", "number").limits(0, 40).unit("dBm"),

		// What Setup > Calibration of the radio measured (linht-cal, caltab.h
		// in LinHT-utils): shown as it is, measured again on the radio. Only
		// the frequency correction may be set by hand.
		field("Calibration", s+"rf.freq_corr", "Frequency correction", "number").limits(-100, 100).unit("ppm").group("Frequency").
			help("Of the reference oscillator. Measured in Setup > Calibration > Freq, or set by hand"),
		field("Calibration", s+"rf.freq_corr_temp", "Measured at", "number").unit("\u00b0C").group("Frequency").measured().nullable().
			help("Temperature of the charger chip. Empty: set by hand"),
		field("Calibration", s+"rf.cpu_ppm", "Processor crystal", "number").unit("ppm").group("Clocks").measured().
			help("Keeps the time while the radio is on"),
		field("Calibration", s+"rf.rtc_xt", "Clock crystal", "number").unit("Hz").scale(1000).group("Clocks").measured().
			help("The battery-backed clock. 0: not measured"),
		field("Calibration", s+"rf.rtc_temp", "Measured at", "number").unit("\u00b0C").group("Clocks").measured(),
		table("Receiver", s+"rf.rx_dc", "DC offset", "MHz", "I", "Q").help("CAL 2, subtracted"),
		table("Receiver", s+"rf.iq_rx", "I/Q correction", "MHz", "Re", "Im").help("CAL 5, at the PGA gain of the measurement"),
		table("Receiver", s+"rf.iq_rx_pga", "I/Q against the PGA gain", "PGA dB", "Re", "Im").help("CAL 5, added to the one above"),
		table("Transmitter", s+"rf.tx_dc_mix", "LO leakage correction", "Mixer dB", "I", "Q").help("CAL 1"),
		table("Transmitter", s+"rf.iq_tx", "I/Q correction", "MHz", "Re", "Im").help("CAL 5, at the mixer gain of the measurement"),
		table("Transmitter", s+"rf.iq_tx_mix", "I/Q against the mixer gain", "Mixer dB", "Re", "Im").help("CAL 5, added to the one above"),
		field("Calibration", s+"rf.calibrated", "LO leakage measured", "bool").group("Transmitter").measured().
			help("CAL 1 has run. Then DC I and Q below are one value of it"),
		field("Calibration", s+"rf.i_dc", "DC, I", "number").group("Transmitter").measured().help("For GNU Radio flowgraphs"),
		field("Calibration", s+"rf.q_dc", "DC, Q", "number").group("Transmitter").measured().help("For GNU Radio flowgraphs"),
		table("Power levels", s+"rf.tx_levels", "FM and M17", "W", "Mixer dB", "Scale").help("Measured with a spectrum analyzer"),
		table("Power levels", s+"rf.tx_levels_lin", "TETRA, SSB, CARI", "W", "Mixer dB", "Amplitude").help("With predistortion, at most 1.6 W"),
		// DAPNET and FART of linht-menu (DAPNET SET, the start of FART)
		field("DAPNET", s+"dapnet.rics", "Own pager addresses", "text").maxLen(60).help("RICs, comma separated"),
		field("DAPNET", s+"dapnet.rubrics", "News rubrics", "text").maxLen(60).help("Kept in MSG, 1 to 95, comma separated"),
		field("FART", s+"fart.freq", "Frequency", "int").limits(420e6, 450e6).unit("MHz").scale(1e6).step(0.0125).dflt("438100000"),
		field("FART", s+"fart.profile", "Profile", "").choice(fartProfiles).dflt("1"),
		field("FART", s+"fart.tx_level", "Transmit power", "").choice(options("0", "50 mW", "1", "100 mW", "2", "500 mW", "3", "1 W", "4", "2 W")).dflt("0"),
		// the SMS tone of linht-menu: set in the Ringtones app, not on this page
		field("", s+"sms.ringtone", "SMS tone", "text").maxLen(13).dflt("Morse SMS"),
		// the predistortion is in tx_cal.yaml (shown from txcal.go), the
		// radio has no bias tee
		hidden(s + "rf.dpd_type"), hidden(s + "rf.dpd_0"), hidden(s + "rf.dpd_1"), hidden(s + "rf.dpd_2"), hidden(s + "rf.bias_t"),
		// the old SSB flowgraph (som_ssb.grc) reads these, the radio no longer
		hidden(s + "rf.iq_bal"), hidden(s + "rf.iq_theta"),
		// from the time of the GNU Radio flowgraphs, read by nothing
		hidden("frontend.rf_switch"), hidden("frontend.tx_enabled"), hidden("frontend.rx_enabled"),
	}
	for _, v := range []struct{ key, name string }{{"vfo_0", "VFO A"}, {"vfo_1", "VFO B"}} {
		p := "channels." + v.key + "."
		for _, c := range []Field{
			field("", p+"active", "Active", "bool"),
			// the receiver: 356 MHz to the top of the SX1255 frequency register
			field("", p+"rx_freq", "Receive frequency", "int").limits(356e6, 511_999_969).scale(1e6).unit("MHz").step(0.0125),
			field("", p+"tx_freq", "Transmit frequency", "int").limits(356e6, 511_999_969).scale(1e6).unit("MHz").step(0.0125),
			field("", p+"bw", "Bandwidth", "number").limits(1e3, 500e3).scale(1e3).unit("kHz"),
			field("", p+"tx_sust", "Transmit hold time", "int").limits(0, 10000).unit("ms"),
			field("", p+"fg", "Program", "text").help("Radio program or GNU Radio flowgraph"),
			field("", p+"extra.mode", "Mode", "text").maxLen(15),
			field("", p+"extra.submode", "Submode", "text").maxLen(15),
			field("", p+"extra.squelch_level", "Power squelch", "number").help("Negative: off"),
			field("", p+"extra.ctcss_tone", "CTCSS tone", "number").limits(0, 300).unit("Hz").help("0: off").nullable(),
			field("", p+"extra.ctcss_tx", "CTCSS on transmit", "bool"),
			field("", p+"extra.ctcss_rx", "CTCSS on receive", "bool"),
			field("", p+"extra.dst", "M17 destination", "text").maxLen(9),
			field("", p+"extra.can", "M17 access number (CAN)", "int").limits(0, 15),
			field("", p+"extra.meta", "M17 META field", "").choice(options("NONE", "None", "TEXT", "Text", "GNSS", "GNSS")),
			field("", p+"extra.encrypted", "Encrypted", "bool"),
			field("", p+"extra.type", "Encryption type", "text").nullable(),
			field("", p+"extra.encr_key", "Encryption key", "secret").nullable(),
			field("", p+"extra.signed", "Signed", "bool"),
			field("", p+"extra.sign_key", "Signing key", "secret").nullable(),
		} {
			c.Section, c.Group = "VFO", v.name
			f = append(f, c)
		}
	}
	return f
}

var byPath = func() map[string]*Field {
	m := map[string]*Field{}
	for i := range Fields {
		m[Fields[i].Path] = &Fields[i]
	}
	return m
}()

// For returns the field of a setting under a key of its own, for lists that
// keep the same value: the channels.
func For(key, path string) Field {
	f := *byPath[path]
	f.Path, f.Section, f.Group = key, "", ""
	return f
}

// Check tells what is wrong with a value of a field, "" if nothing is.
func (f Field) Check(value string) string { return check(&entry{path: f.Path}, &f, value) }
