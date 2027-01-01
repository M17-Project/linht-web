package settings

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
)

// The time zone is a region of /usr/share/zoneinfo (settings.timezone_name),
// with summer time where the region has it. linht-menu shows its offset and
// steps through tzList in Setup. settings.timezone keeps the offset in hours
// for files without a region.

// tzList is tz_list of linht-menu: every offset there is, a whole hour as
// Etc/GMT (no summer time), a half or quarter hour as a region that has it.
// Keep them the same as there.
var tzList = []struct {
	min  int
	zone string
}{
	{-720, "Etc/GMT+12"}, {-660, "Etc/GMT+11"}, {-600, "Etc/GMT+10"}, {-570, "Pacific/Marquesas"},
	{-540, "Etc/GMT+9"}, {-480, "Etc/GMT+8"}, {-420, "Etc/GMT+7"}, {-360, "Etc/GMT+6"},
	{-300, "Etc/GMT+5"}, {-240, "Etc/GMT+4"}, {-210, "America/St_Johns"}, {-180, "Etc/GMT+3"},
	{-120, "Etc/GMT+2"}, {-60, "Etc/GMT+1"}, {0, "Etc/UTC"}, {60, "Etc/GMT-1"},
	{120, "Etc/GMT-2"}, {180, "Etc/GMT-3"}, {210, "Asia/Tehran"}, {240, "Etc/GMT-4"},
	{270, "Asia/Kabul"}, {300, "Etc/GMT-5"}, {330, "Asia/Kolkata"}, {345, "Asia/Kathmandu"},
	{360, "Etc/GMT-6"}, {390, "Asia/Yangon"}, {420, "Etc/GMT-7"}, {480, "Etc/GMT-8"},
	{525, "Australia/Eucla"}, {540, "Etc/GMT-9"}, {570, "Australia/Darwin"}, {600, "Etc/GMT-10"},
	{630, "Australia/Lord_Howe"}, {660, "Etc/GMT-11"}, {720, "Etc/GMT-12"}, {765, "Pacific/Chatham"},
	{780, "Etc/GMT-13"}, {840, "Etc/GMT-14"},
}

// zoneOfHours is the zone that linht-menu takes for an offset in hours (of
// an older file): the nearest of tzList
func zoneOfHours(h float64) string {
	min := int(math.Round(h * 60))
	best := 0
	for i, z := range tzList {
		if abs(z.min-min) < abs(tzList[best].min-min) {
			best = i
		}
	}
	return tzList[best].zone
}

func abs(a int) int {
	if a < 0 {
		return -a
	}
	return a
}

// offsetText is "UTC", "UTC+2", "UTC+5:30" as in Setup
func offsetText(sec int) string {
	min := sec / 60
	a := abs(min)
	switch {
	case min == 0:
		return "UTC"
	case a%60 != 0:
		return fmt.Sprintf("UTC%c%d:%02d", "+-"[btoi(min < 0)], a/60, a%60)
	}
	return fmt.Sprintf("UTC%c%d", "+-"[btoi(min < 0)], a/60)
}

func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}

// areas are the choices of settings.timezone_name: areas by their cities, each a
// region of /usr/share/zoneinfo with its summer time (settings.timezone_summer
// switches that off), sorted by the offset without summer time
var areas = []struct {
	min        int
	name, zone string
}{
	{-660, "Pago Pago", "Pacific/Pago_Pago"},
	{-600, "Honolulu", "Pacific/Honolulu"},
	{-600, "Adak", "America/Adak"},
	{-570, "Marquesas", "Pacific/Marquesas"},
	{-540, "Anchorage", "America/Anchorage"},
	{-480, "Los Angeles, Vancouver", "America/Los_Angeles"},
	{-420, "Denver, Calgary", "America/Denver"},
	{-420, "Phoenix", "America/Phoenix"},
	{-360, "Chicago, Winnipeg", "America/Chicago"},
	{-360, "Mexico City", "America/Mexico_City"},
	{-300, "New York, Toronto", "America/New_York"},
	{-300, "Bogota, Lima", "America/Bogota"},
	{-240, "Halifax", "America/Halifax"},
	{-240, "Caracas, La Paz", "America/Caracas"},
	{-240, "Santiago", "America/Santiago"},
	{-210, "St. John's", "America/St_Johns"},
	{-180, "Sao Paulo, Buenos Aires", "America/Sao_Paulo"},
	{-120, "Nuuk", "America/Nuuk"},
	{-60, "Ponta Delgada", "Atlantic/Azores"},
	{-60, "Praia", "Atlantic/Cape_Verde"},
	{0, "London, Dublin, Lisbon", "Europe/London"},
	{0, "Reykjavik, Dakar", "Atlantic/Reykjavik"},
	{60, "Berlin, Paris, Warsaw", "Europe/Berlin"},
	{60, "Lagos, Kinshasa", "Africa/Lagos"},
	{120, "Kyiv, Athens, Helsinki", "Europe/Kyiv"},
	{120, "Jerusalem", "Asia/Jerusalem"},
	{120, "Cairo", "Africa/Cairo"},
	{120, "Johannesburg", "Africa/Johannesburg"},
	{180, "Moscow, Istanbul, Minsk", "Europe/Istanbul"},
	{180, "Nairobi, Riyadh", "Asia/Riyadh"},
	{210, "Tehran", "Asia/Tehran"},
	{240, "Dubai, Baku", "Asia/Dubai"},
	{270, "Kabul", "Asia/Kabul"},
	{300, "Karachi, Tashkent", "Asia/Karachi"},
	{330, "Delhi, Colombo", "Asia/Kolkata"},
	{345, "Kathmandu", "Asia/Kathmandu"},
	{360, "Dhaka, Almaty", "Asia/Dhaka"},
	{390, "Yangon", "Asia/Yangon"},
	{420, "Bangkok, Hanoi, Jakarta", "Asia/Bangkok"},
	{480, "Beijing, Singapore, Manila", "Asia/Shanghai"},
	{480, "Perth", "Australia/Perth"},
	{525, "Eucla", "Australia/Eucla"},
	{540, "Tokyo, Seoul", "Asia/Tokyo"},
	{570, "Darwin", "Australia/Darwin"},
	{570, "Adelaide", "Australia/Adelaide"},
	{600, "Brisbane", "Australia/Brisbane"},
	{600, "Sydney, Melbourne", "Australia/Sydney"},
	{630, "Lord Howe", "Australia/Lord_Howe"},
	{660, "Honiara", "Pacific/Guadalcanal"},
	{720, "Auckland, Wellington", "Pacific/Auckland"},
	{720, "Suva", "Pacific/Fiji"},
	{765, "Chatham", "Pacific/Chatham"},
	{780, "Nuku'alofa, Apia", "Pacific/Tongatapu"},
	{840, "Kiritimati", "Pacific/Kiritimati"},
}

// offsets is the offset of a zone without and with summer time, seconds
func offsets(zone string) (int, int, bool) {
	loc, err := time.LoadLocation(zone)
	if err != nil {
		return 0, 0, false
	}
	y := time.Now().Year()
	_, jan := time.Date(y, 1, 1, 12, 0, 0, 0, loc).Zone()
	_, jul := time.Date(y, 7, 1, 12, 0, 0, 0, loc).Zone()
	if jan > jul {
		jan, jul = jul, jan // the southern half of the world
	}
	return jan, jul, true
}

// zones are the areas for the page, "UTC+2: Kyiv, Athens, Helsinki"
var zones = func() []Option {
	o := []Option{{Value: "Etc/UTC", Label: "UTC"}}
	for _, a := range areas {
		std, _, ok := offsets(a.zone)
		if !ok {
			continue
		}
		o = append(o, Option{Value: a.zone, Label: offsetText(std) + ": " + a.name})
	}
	return o
}()

// zoneLabels names the zones of the radio's Setup that are no area: the
// fixed offsets, as they come from Setup or from an older file
var zoneLabels = func() map[string]string {
	m := map[string]string{}
	for _, z := range tzList {
		if strings.HasPrefix(z.zone, "Etc/") && z.zone != "Etc/UTC" {
			m[z.zone] = offsetText(z.min*60) + ", fixed"
		}
	}
	return m
}()

// derived gives the value of a missing setting that follows from another
// one, as the programs take it
var derived = map[string]func(list []entry) string{
	"settings.timezone_name": func(list []entry) string {
		h := 0.0
		if e := find(list, "settings.timezone"); e != nil {
			h, _ = strconv.ParseFloat(e.value(), 64)
		}
		return zoneOfHours(h)
	},
}

// defaultOf is the value of a setting that the file does not have yet
func defaultOf(f *Field, list []entry) string {
	if d, ok := derived[f.Path]; ok {
		return d(list)
	}
	return f.Default
}
