package ringtones

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"linht-web/internal/settings"
)

type tester struct {
	t    *testing.T
	h    http.Handler
	dir  string
	file string
}

func newTester(t *testing.T, yaml string) *tester {
	root := t.TempDir()
	ts := &tester{t: t, dir: filepath.Join(root, "ringtones"), file: filepath.Join(root, "settings.yaml")}
	os.WriteFile(ts.file, []byte(yaml), 0o644)
	mux := http.NewServeMux()
	(&Tones{Dir: ts.dir, Store: &settings.Store{Path: ts.file}}).Routes(mux)
	ts.h = mux
	return ts
}

func (ts *tester) do(method, path, body string) (int, map[string]any, string) {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	if method == "PUT" && strings.Contains(path, "/file/") {
		r.Header.Set("Content-Type", "application/octet-stream")
	}
	w := httptest.NewRecorder()
	ts.h.ServeHTTP(w, r)
	var v map[string]any
	json.Unmarshal(w.Body.Bytes(), &v)
	return w.Code, v, w.Body.String()
}

func names(v map[string]any) []string {
	var n []string
	for _, t := range v["tones"].([]any) {
		n = append(n, t.(map[string]any)["name"].(string))
	}
	return n
}

const yaml = "settings:\n  callsign: \"L1NHT\"\n"

func TestListAndChoose(t *testing.T) {
	ts := newTester(t, yaml)
	code, v, _ := ts.do("GET", "/api/ringtones", "")
	if code != 200 || len(names(v)) != 6 || v["chosen"] != "Morse SMS" {
		t.Fatalf("%d %v", code, v)
	}
	if code, _, body := ts.do("PUT", "/api/ringtones/chosen", `{"name":"Fur Elise"}`); code != 200 {
		t.Fatalf("choose: %d %s", code, body)
	}
	data, _ := os.ReadFile(ts.file)
	if !strings.Contains(string(data), "  sms:\n    ringtone: Fur Elise") {
		t.Errorf("the setting was not added:\n%s", data)
	}
	if code, _, _ := ts.do("PUT", "/api/ringtones/chosen", `{"name":"Nothing"}`); code != 404 {
		t.Errorf("an unknown tone: %d", code)
	}
	if code, v, _ := ts.do("PUT", "/api/ringtones/chosen", `{"name":"off"}`); code != 200 || v["chosen"] != "off" {
		t.Errorf("off: %d %v", code, v)
	}
}

func TestUploadRenameRemove(t *testing.T) {
	ts := newTester(t, yaml)
	// in this order: the second My tune is the one refused
	for _, c := range []struct {
		name string
		want int
	}{
		{"My tune.mp3", 200},
		{"chime.rtttl", 200},
		{"picture.png", 400},
		{"A very long name.mp3", 400}, // 16 bytes
		{"Beep.wav", 409},             // a built-in name
		{"off.mp3", 400},
		{"za\u017c\u00f3\u0142\u0107.mp3", 200}, // 10 bytes in UTF-8
		{"za\u017c\u00f3\u0142\u0107g\u0119\u015bl\u0105.mp3", 400}, // 17 bytes
		{"My tune.ogg", 409}, // the same name as My tune.mp3
	} {
		name, want := c.name, c.want

		body := "ID3 data"
		if strings.HasSuffix(name, ".rtttl") {
			body = "Chime:d=8,o=6,b=120:c,e,g"
		}
		if code, _, b := ts.do("PUT", "/api/ringtones/file/"+strings.ReplaceAll(name, " ", "%20"), body); code != want {
			t.Errorf("%s: %d, want %d (%s)", name, code, want, b)
		}
	}
	_, v, _ := ts.do("GET", "/api/ringtones", "")
	if got := strings.Join(names(v)[6:], ","); got != "My tune,chime,za\u017c\u00f3\u0142\u0107" {
		t.Errorf("own tones: %s", got)
	}
	// the RTTTL text for the player of the page, the sound file as it is
	if _, v, _ := ts.do("GET", "/api/ringtones/tune?name=chime", ""); v["rtttl"] != "Chime:d=8,o=6,b=120:c,e,g" {
		t.Errorf("rtttl: %v", v)
	}
	if code, _, body := ts.do("GET", "/api/ringtones/tune?name=My%20tune", ""); code != 200 || body != "ID3 data" {
		t.Errorf("sound: %d %q", code, body)
	}
	if _, v, _ := ts.do("GET", "/api/ringtones/tune?name=Fur%20Elise", ""); !strings.HasPrefix(v["rtttl"].(string), "Elise:") {
		t.Errorf("built-in: %v", v)
	}
	// choose, rename: the setting follows, remove: back to the default
	ts.do("PUT", "/api/ringtones/chosen", `{"name":"chime"}`)
	if code, v, b := ts.do("POST", "/api/ringtones/rename", `{"name":"chime","to":"Door bell"}`); code != 200 || v["chosen"] != "Door bell" {
		t.Fatalf("rename: %d %s", code, b)
	}
	if _, err := os.Stat(filepath.Join(ts.dir, "Door bell.rtttl")); err != nil {
		t.Error(err)
	}
	if code, _, _ := ts.do("POST", "/api/ringtones/rename", `{"name":"Door bell","to":"My tune"}`); code != 409 {
		t.Errorf("rename to a name in use: %d", code)
	}
	if code, v, _ := ts.do("DELETE", "/api/ringtones/file?name=Door%20bell", ""); code != 200 || v["chosen"] != "Morse SMS" {
		t.Errorf("remove the chosen one: %d %v", code, v)
	}
	if code, _, _ := ts.do("DELETE", "/api/ringtones/file?name=Beep", ""); code != 404 {
		t.Errorf("remove a built-in one: %d", code)
	}
}

func TestTooLarge(t *testing.T) {
	ts := newTester(t, yaml)
	r := httptest.NewRequest("PUT", "/api/ringtones/file/big.mp3", strings.NewReader(strings.Repeat("x", MaxBytes+1)))
	r.Header.Set("Content-Type", "application/octet-stream")
	w := httptest.NewRecorder()
	ts.h.ServeHTTP(w, r)
	if w.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("%d %s", w.Code, w.Body)
	}
	if _, err := os.Stat(filepath.Join(ts.dir, "big.mp3")); err == nil {
		t.Error("the file is there")
	}
}
