package settings

import (
	"strings"
	"testing"
)

func TestZones(t *testing.T) {
	// each area has the offset it is sorted by, as the database says
	for _, a := range areas {
		std, _, ok := offsets(a.zone)
		if !ok {
			t.Errorf("%s: no %s in the database", a.name, a.zone)
		} else if std/60 != a.min {
			t.Errorf("%s (%s): %d min, not %d", a.name, a.zone, std/60, a.min)
		}
	}
	label := map[string]string{}
	for _, o := range zones {
		label[o.Value] = o.Label
	}
	for zone, want := range map[string]string{
		"Etc/UTC":          "UTC",
		"Europe/Berlin":    "UTC+1: Berlin, Paris, Warsaw",
		"Europe/Kyiv":      "UTC+2: Kyiv, Athens, Helsinki",
		"Asia/Kolkata":     "UTC+5:30: Delhi, Colombo",
		"America/New_York": "UTC-5: New York, Toronto",
		"Australia/Sydney": "UTC+10: Sydney, Melbourne",
		"America/Phoenix":  "UTC-7: Phoenix",
	} {
		if label[zone] != want {
			t.Errorf("%s: %q, want %q", zone, label[zone], want)
		}
	}
	if len(zones) != len(areas)+1 {
		t.Errorf("%d choices for %d areas", len(zones), len(areas))
	}
	if zoneLabels["Etc/GMT-2"] != "UTC+2, fixed" || zoneLabels["Etc/GMT+9"] != "UTC-9, fixed" {
		t.Errorf("fixed: %q %q", zoneLabels["Etc/GMT-2"], zoneLabels["Etc/GMT+9"])
	}
	// an older file: the offset in hours, as linht-menu takes it
	for h, want := range map[float64]string{2: "Etc/GMT-2", 0: "Etc/UTC", 5.5: "Asia/Kolkata", -3.5: "America/St_Johns", 5.75: "Asia/Kathmandu", 2.2: "Etc/GMT-2"} {
		if z := zoneOfHours(h); z != want {
			t.Errorf("%v h: %s, want %s", h, z, want)
		}
	}
	list, _ := parse([]byte("settings:\n  timezone: 5.5                 #UTC-referenced timezone offset\n"))
	if d := defaultOf(byPath["settings.timezone_name"], list); d != "Asia/Kolkata" {
		t.Errorf("the zone of 5.5: %s", d)
	}
	out, _, invalid, err := apply([]byte("settings:\n  timezone: 2.0                 #UTC-referenced timezone offset\n"),
		[]Change{{"settings.timezone_name", "Etc/GMT-2", "Europe/Kyiv"}, {"settings.timezone_summer", "true", "false"}})
	if err != nil || invalid != nil || !strings.Contains(string(out), "timezone_name: Europe/Kyiv") || !strings.Contains(string(out), "timezone_summer: false") {
		t.Errorf("%s %v %v", out, invalid, err)
	}
	// a fixed offset of Setup is no area, but may be in the file
	if msg := byPath["settings.timezone_name"].Check("Etc/GMT-2"); msg != "" {
		t.Errorf("Etc/GMT-2: %s", msg)
	}
}
