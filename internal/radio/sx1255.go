package radio

import (
	"fmt"
	"math"
)

// Registers of the SX1255 that are used here.
const (
	regMode    = 0x00
	regFreqRX  = 0x01 // to 0x03
	regFreqTX  = 0x04 // to 0x06
	regVersion = 0x07
	regTXFE1   = 0x08 // DAC and mixer gain
	regRXFE1   = 0x0C // LNA and PGA gain
	regStat    = 0x11
	regLast    = 0x13
)

// Bits of regMode.
const (
	modeRef = 1 << iota
	modeRX
	modeTX
	modePA
)

const (
	crystal = 32e6        // Hz
	minFreq = 356e6       // the PLL locks down to 356 MHz
	maxFreq = 511_999_969 // the top of the frequency register, (2^24 - 1) * 32 MHz / 2^20
)

var registerNames = [regLast + 1]string{
	"MODE", "FRFH_RX", "FRFM_RX", "FRFL_RX", "FRFH_TX", "FRFM_TX", "FRFL_TX", "VERSION",
	"TXFE1", "TXFE2", "TXFE3", "TXFE4", "RXFE1", "RXFE2", "RXFE3", "IO_MAP", "CK_SEL", "STAT", "IISM", "DIG_BRIDGE",
}

var registerTexts = [regLast + 1]string{
	"Operating mode", "RX frequency, high", "RX frequency, middle", "RX frequency, low",
	"TX frequency, high", "TX frequency, middle", "TX frequency, low", "Chip version",
	"TX DAC and mixer gain", "TX mixer tank", "TX PLL bandwidth and filter", "TX DAC bandwidth",
	"RX LNA and PGA gain", "RX ADC bandwidth and trim", "RX PLL bandwidth and temperature", "DIO pins",
	"Clock and loopback", "Status", "I/Q interface", "Digital bridge",
}

var modes = map[string]byte{
	"sleep":       0,
	"standby":     modeRef,
	"rx":          modeRef | modeRX,
	"tx":          modeRef | modeTX,
	"tx_full":     modeRef | modeTX | modePA,
	"full_duplex": modeRef | modeRX | modeTX | modePA,
}

var lnaGains = map[int]byte{48: 1, 42: 2, 36: 3, 24: 4, 12: 5, 0: 6}

// Register is one register for the page.
type Register struct {
	Address  int    `json:"address"`
	Name     string `json:"name"`
	Text     string `json:"text"`
	Value    int    `json:"value"`
	ReadOnly bool   `json:"readonly"`
}

// Chip is the state of the SX1255.
type Chip struct {
	Version   string     `json:"version"`
	Mode      string     `json:"mode"` // "" if it is none of the usual ones
	RX        bool       `json:"rx"`
	TX        bool       `json:"tx"`
	PA        bool       `json:"pa"`
	FreqRX    float64    `json:"freq_rx"` // Hz
	FreqTX    float64    `json:"freq_tx"`
	LNA       int        `json:"lna"` // dB, -1: unknown
	PGA       int        `json:"pga"`
	DAC       int        `json:"dac"`
	Mixer     float64    `json:"mixer"`
	LockRX    bool       `json:"lock_rx"`
	LockTX    bool       `json:"lock_tx"`
	Clock     bool       `json:"clock"`
	Registers []Register `json:"registers"`
}

// readChip reads all registers. This changes nothing in the chip, so it can
// be done while the radio is in use.
func readChip(hw Hardware) (*Chip, error) {
	var v [regLast + 1]byte
	c := &Chip{Registers: make([]Register, len(v)), LNA: -1}
	empty := true
	for i := range v {
		b, err := hw.Read(byte(i))
		if err != nil {
			return nil, err
		}
		v[i] = b
		empty = empty && (b == v[0]) && (b == 0 || b == 0xff)
		c.Registers[i] = Register{i, registerNames[i], registerTexts[i], int(b), i == regVersion || i == regStat}
	}
	if empty {
		return nil, fmt.Errorf("the SX1255 does not answer")
	}
	freq := func(i int) float64 {
		return math.Round(float64(uint32(v[i])<<16|uint32(v[i+1])<<8|uint32(v[i+2])) * crystal / (1 << 20))
	}
	m := v[regMode]
	c.Version = fmt.Sprintf("%d.%d", v[regVersion]>>4, v[regVersion]&15)
	for name, bits := range modes {
		if m&15 == bits {
			c.Mode = name
		}
	}
	c.RX, c.TX, c.PA = m&modeRX != 0, m&modeTX != 0, m&modePA != 0
	c.FreqRX, c.FreqTX = freq(regFreqRX), freq(regFreqTX)
	for db, bits := range lnaGains {
		if v[regRXFE1]>>5 == bits {
			c.LNA = db
		}
	}
	c.PGA = int(v[regRXFE1]>>1&15) * 2
	c.DAC = int(v[regTXFE1]>>4&3)*3 - 9
	c.Mixer = float64(v[regTXFE1]&15)*2 - 37.5
	c.LockTX, c.LockRX, c.Clock = v[regStat]&1 != 0, v[regStat]&2 != 0, v[regStat]&4 != 0
	return c, nil
}

func setFreq(hw Hardware, first byte, hz float64) error {
	if !(hz >= minFreq && hz <= maxFreq) {
		return fmt.Errorf("the frequency must be from 356 to 512 MHz")
	}
	v := uint32(math.Round(hz * (1 << 20) / crystal))
	for i, b := range []byte{byte(v >> 16), byte(v >> 8), byte(v)} {
		if err := hw.Write(first+byte(i), b); err != nil {
			return err
		}
	}
	return nil
}

// update changes some bits of a register.
func update(hw Hardware, reg, mask, value byte) error {
	old, err := hw.Read(reg)
	if err != nil {
		return err
	}
	return hw.Write(reg, old&^mask|value&mask)
}

func setGain(hw Hardware, name string, db float64) error {
	step := func(low, high, size float64) (byte, error) {
		n := (db - low) / size
		if db < low || db > high || n != math.Trunc(n) {
			return 0, fmt.Errorf("the gain must be from %v to %v dB in steps of %v dB", low, high, size)
		}
		return byte(n), nil
	}
	switch name {
	case "lna":
		bits, ok := lnaGains[int(db)]
		if !ok || db != math.Trunc(db) {
			return fmt.Errorf("the LNA gain must be 48, 42, 36, 24, 12 or 0 dB")
		}
		return update(hw, regRXFE1, 0xE0, bits<<5)
	case "pga":
		n, err := step(0, 30, 2)
		if err != nil {
			return err
		}
		return update(hw, regRXFE1, 0x1E, n<<1)
	case "dac":
		n, err := step(-9, 0, 3)
		if err != nil {
			return err
		}
		return update(hw, regTXFE1, 0x70, n<<4)
	case "mixer":
		n, err := step(-37.5, -7.5, 2)
		if err != nil {
			return err
		}
		return update(hw, regTXFE1, 0x0F, n)
	}
	return fmt.Errorf("unknown gain %q", name)
}
