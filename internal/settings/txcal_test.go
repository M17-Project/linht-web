package settings

import (
	"os"
	"path/filepath"
	"testing"
)

func TestTxCal(t *testing.T) {
	dir := t.TempDir()
	own, dflt := filepath.Join(dir, "own.yaml"), filepath.Join(dir, "default.yaml")
	s := &Store{TxCal: []string{own, dflt}}
	v, err := s.txCal()
	if err != nil || v.(map[string]any)["file"] != "" {
		t.Fatalf("without files: %v %v", v, err)
	}
	os.WriteFile(dflt, []byte("tx_cal:\n  - mix_gain: -25.5\n    amplitude: 0.5\n    i_dc: 0.1585\n"), 0o644)
	os.WriteFile(own, []byte(`# a comment
tx_cal:
  - mix_gain: -19.5          # recommended
    amplitude: 0.8
    i_dc: 0.0867
    q_dc: 0.0634
    dpd_re: [1.0751, -2.1413, 1.0781]  # CAL 4
    dpd_im: [0.0737, -0.2494, 0.1744]
    acpr: -46.7
  - mix_gain: -31.5          # LO correction only
    amplitude: 0.5
    i_dc: 0.3040
`), 0o644)
	v, err = s.txCal()
	m := v.(map[string]any)
	e := m["entries"].([]TxCal)
	if err != nil || m["file"] != own || m["own"] != true || len(e) != 2 || e[0].MixGain != -19.5 || len(e[0].DPDRe) != 3 ||
		e[0].DPDIm[1] != -0.2494 || *e[0].ACPR != -46.7 || e[1].QDC != nil || e[1].DPDRe != nil {
		t.Errorf("own file: %+v %v", m, err)
	}
	// no own file: the default
	s = &Store{TxCal: []string{filepath.Join(dir, "none.yaml"), dflt}}
	if v, _ := s.txCal(); v.(map[string]any)["file"] != dflt || v.(map[string]any)["own"] != false {
		t.Errorf("default file: %v", v)
	}
}
