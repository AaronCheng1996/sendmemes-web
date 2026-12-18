package plugins

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func write(t *testing.T, dir, name, body string) {
	t.Helper()
	p := filepath.Join(dir, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func byFolder(list []Plugin) map[string]Plugin {
	out := map[string]Plugin{}
	for _, p := range list {
		out[p.Folder] = p
	}
	return out
}

func TestScanChecksEachManifest(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "good/plugin.json", `{"id":"comic-x","name":"Comic X","version":"1.0.0","entry":"index.js","styles":["x.css"]}`)
	write(t, dir, "good/index.js", "export default () => {}")
	write(t, dir, "good/x.css", "")
	write(t, dir, "twin/plugin.json", `{"id":"comic-x","entry":"index.js"}`)
	write(t, dir, "twin/index.js", "")
	write(t, dir, "badid/plugin.json", `{"id":"Comic X","entry":"index.js"}`)
	write(t, dir, "escape/plugin.json", `{"id":"escape","entry":"../good/index.js"}`)
	write(t, dir, "missing/plugin.json", `{"id":"missing","entry":"gone.js"}`)
	write(t, dir, "notjs/plugin.json", `{"id":"notjs","entry":"index.html"}`)
	write(t, dir, "notjs/index.html", "")
	write(t, dir, "future/plugin.json", `{"id":"future","entry":"index.js","api":99}`)
	write(t, dir, "future/index.js", "")
	write(t, dir, "broken/plugin.json", `{"id":`)
	write(t, dir, "notes/readme.txt", "not a plugin")
	write(t, dir, ".hidden/plugin.json", `{"id":"hidden","entry":"index.js"}`)

	got := byFolder(New(dir, "").List())
	if len(got) != 8 {
		t.Fatalf("found %d plugins, want 8: %v", len(got), got)
	}
	if p := got["good"]; !p.Loaded() || p.ID != "comic-x" || p.Name != "Comic X" {
		t.Fatalf("good: %+v", p)
	}
	for folder, want := range map[string]string{
		"twin":    "already used",
		"badid":   "lower-case",
		"escape":  "inside the plugin's folder",
		"missing": "is not in the plugin's folder",
		"notjs":   "must end in .js or .mjs",
		"future":  "plugin API 99",
		"broken":  "not valid JSON",
	} {
		if p := got[folder]; !strings.Contains(p.Error, want) {
			t.Errorf("%s: error %q, want it to mention %q", folder, p.Error, want)
		}
	}
	if n := len(New(dir, "").Loaded()); n != 1 {
		t.Fatalf("%d loaded, want 1", n)
	}
}

func TestNoFolderMeansNoPlugins(t *testing.T) {
	if l := New(filepath.Join(t.TempDir(), "absent"), "").List(); l == nil || len(l) != 0 {
		t.Fatalf("got %v", l)
	}
}

func TestOpenStaysInsideThePlugin(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "p/plugin.json", `{"id":"p","entry":"index.js"}`)
	write(t, dir, "p/index.js", "export default () => {}")
	write(t, dir, "p/lib/util.js", "util")
	write(t, dir, "p/.env", "SECRET=1")
	write(t, dir, "secret.txt", "outside")
	r := New(dir, "")

	f, err := r.Open("p", "lib/util.js")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(f)
	f.Close()
	if string(b) != "util" {
		t.Fatalf("read %q", b)
	}
	for _, name := range []string{"../secret.txt", "lib/../../secret.txt", ".env", "/etc/passwd", "lib", "", "lib//util.js", "nope.js"} {
		if f, err := r.Open("p", name); !errors.Is(err, ErrNotFound) {
			if f != nil {
				f.Close()
			}
			t.Errorf("%q: err %v, want ErrNotFound", name, err)
		}
	}
	if _, err := r.Open("other", "index.js"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown plugin: %v", err)
	}
}

func TestPluginsAreFoundAgainAfterAWhile(t *testing.T) {
	dir := t.TempDir()
	now := time.Unix(0, 0)
	r := New(dir, "")
	r.now = func() time.Time { return now }
	if len(r.List()) != 0 {
		t.Fatal("empty folder")
	}
	write(t, dir, "p/plugin.json", `{"id":"p","entry":"index.js"}`)
	write(t, dir, "p/index.js", "")
	if len(r.List()) != 0 {
		t.Fatal("rescanned too soon")
	}
	now = now.Add(rescanAfter)
	if len(r.Loaded()) != 1 {
		t.Fatal("a new plugin was not found")
	}
}

func TestAPluginTurnedOffStaysOff(t *testing.T) {
	dir, state := t.TempDir(), filepath.Join(t.TempDir(), "plugins.json")
	write(t, dir, "p/plugin.json", `{"id":"p","entry":"index.js"}`)
	write(t, dir, "p/index.js", "")
	r := New(dir, state)
	if err := r.SetEnabled("p", false); err != nil {
		t.Fatal(err)
	}
	if p := r.List()[0]; !p.Disabled || p.Loaded() {
		t.Fatalf("after turning it off: %+v", p)
	}
	if _, err := r.Open("p", "index.js"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a plugin turned off is still served: %v", err)
	}

	// A restart remembers.
	again := New(dir, state)
	if len(again.Loaded()) != 0 {
		t.Fatal("turned back on by a restart")
	}
	if err := again.SetEnabled("p", true); err != nil {
		t.Fatal(err)
	}
	if len(New(dir, state).Loaded()) != 1 {
		t.Fatal("turning it on was not saved")
	}
	if err := again.SetEnabled("Not An Id", false); !errors.Is(err, ErrNotFound) {
		t.Fatalf("bad id: %v", err)
	}
}
