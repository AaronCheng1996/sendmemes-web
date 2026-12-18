package httpapi

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/AaronCheng1996/sendmemes-web/internal/plugins"
)

func TestPluginsAreServedToPeopleSignedIn(t *testing.T) {
	s := site(t)
	dir := t.TempDir()
	for name, body := range map[string]string{
		"comic/plugin.json":  `{"id":"comic","name":"Comic","version":"1.2.0","entry":"main.js","styles":["comic.css"]}`,
		"comic/main.js":      "export default (api) => {}",
		"comic/comic.css":    ".x{}",
		"broken/plugin.json": `{"id":"broken","entry":"missing.js"}`,
	} {
		file := filepath.Join(dir, filepath.FromSlash(name))
		os.MkdirAll(filepath.Dir(file), 0o755)
		if err := os.WriteFile(file, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	s.server.Plugins = plugins.New(dir, "")

	if w := do(s, "GET", "/api/plugins", ""); w.Code != http.StatusUnauthorized {
		t.Fatalf("signed out: %d", w.Code)
	}
	if w := do(s, "GET", "/plugins/comic/main.js", ""); w.Code != http.StatusUnauthorized {
		t.Fatalf("signed out file: %d", w.Code)
	}

	w := do(s.as("friend"), "GET", "/api/plugins", "")
	var list struct {
		Items []pluginJSON `json:"items"`
		API   int          `json:"api"`
	}
	if err := json.NewDecoder(w.Body).Decode(&list); err != nil || w.Code != http.StatusOK {
		t.Fatalf("list: %d %v", w.Code, err)
	}
	if len(list.Items) != 1 || list.Items[0].Entry != "/plugins/comic/main.js" || list.Items[0].Styles[0] != "/plugins/comic/comic.css" || list.API != plugins.APIVersion {
		t.Fatalf("list: %+v", list)
	}

	w = do(s.as("friend"), "GET", "/plugins/comic/main.js", "")
	if w.Code != http.StatusOK || w.Header().Get("Content-Type") != "text/javascript; charset=utf-8" || w.Body.String() != "export default (api) => {}" {
		t.Fatalf("entry: %d %q %q", w.Code, w.Header().Get("Content-Type"), w.Body.String())
	}
	if w := do(s.as("friend"), "GET", "/plugins/comic/comic.css", ""); w.Header().Get("Content-Type") != "text/css; charset=utf-8" {
		t.Fatalf("style type %q", w.Header().Get("Content-Type"))
	}
	for _, path := range []string{"/plugins/comic/plugin.json/../../broken/plugin.json", "/plugins/broken/plugin.json", "/plugins/comic/nope.js", "/plugins/comic/%2e%2e/broken/plugin.json"} {
		if w := do(s.as("friend"), "GET", path, ""); w.Code == http.StatusOK {
			t.Errorf("%s was served", path)
		}
	}

	w = do(s.as("admin"), "GET", "/api/admin/status", "")
	var status struct {
		Plugins struct {
			Items []plugins.Plugin `json:"items"`
		} `json:"plugins"`
	}
	if err := json.NewDecoder(w.Body).Decode(&status); err != nil {
		t.Fatal(err)
	}
	if len(status.Plugins.Items) != 2 || status.Plugins.Items[0].Error == "" || status.Plugins.Items[1].Error != "" {
		t.Fatalf("status: %+v", status.Plugins)
	}

	if w := do(s.as("friend"), "PATCH", "/api/admin/plugins/comic", `{"enabled":false}`); w.Code != http.StatusForbidden {
		t.Fatalf("a friend turned a plugin off: %d", w.Code)
	}
	if w := do(s.as("admin"), "PATCH", "/api/admin/plugins/comic", `{"enabled":false}`); w.Code != http.StatusNoContent {
		t.Fatalf("turning it off: %d %s", w.Code, w.Body)
	}
	if w := do(s.as("friend"), "GET", "/plugins/comic/main.js", ""); w.Code != http.StatusNotFound {
		t.Fatalf("a plugin turned off is still served: %d", w.Code)
	}
	if w := do(s.as("admin"), "PATCH", "/api/admin/plugins/comic", `{}`); w.Code != http.StatusBadRequest {
		t.Fatalf("no enabled: %d", w.Code)
	}
}
