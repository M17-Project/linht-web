package settings

import (
	"errors"
	"io/fs"
	"net/http"
	"os"

	"gopkg.in/yaml.v3"

	"linht-web/internal/web"
)

// TxCal is one entry of tx_cal.yaml: the TX calibration at one mixer gain
// and level (CAL 4 of the radio). linht-tetra, linht-analog and linht-cari
// read it (tx_cal_load() of LinHT-utils/linht-tetra/mod.c).
type TxCal struct {
	MixGain   float64   `yaml:"mix_gain" json:"mix_gain"`
	Amplitude float64   `yaml:"amplitude" json:"amplitude"`
	IDC       *float64  `yaml:"i_dc" json:"i_dc"`
	QDC       *float64  `yaml:"q_dc" json:"q_dc"`
	DPDRe     []float64 `yaml:"dpd_re" json:"dpd_re,omitempty"` // c2, c4, c6 of G(a)
	DPDIm     []float64 `yaml:"dpd_im" json:"dpd_im,omitempty"`
	ACPR      *float64  `yaml:"acpr" json:"acpr"`
}

// txCal reads the first of the files that exists: the radio's own, then the
// default of the image, as the programs do.
func (s *Store) txCal() (any, error) {
	for _, path := range s.TxCal {
		data, err := os.ReadFile(path)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		var f struct {
			TxCal []TxCal `yaml:"tx_cal"`
		}
		if err := yaml.Unmarshal(data, &f); err != nil {
			return nil, web.Errorf(http.StatusUnprocessableEntity, "%s is damaged: %v", path, err)
		}
		return map[string]any{"file": path, "own": path == s.TxCal[0], "entries": f.TxCal}, nil
	}
	return map[string]any{"file": "", "own": false, "entries": []TxCal{}}, nil
}
