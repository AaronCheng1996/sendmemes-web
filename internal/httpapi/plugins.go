package httpapi

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"path"
	"strings"

	"github.com/AaronCheng1996/sendmemes-web/internal/account"
	"github.com/AaronCheng1996/sendmemes-web/internal/plugins"
)

// pluginJSON is what the web app needs to load a plugin.
type pluginJSON struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Version string   `json:"version"`
	Entry   string   `json:"entry"`
	Styles  []string `json:"styles"`
}

// pluginList names the plugins the web app should load, with where to load
// them from. Broken ones are left out; the admin page says what is wrong.
func (s *Server) pluginList(w http.ResponseWriter, _ *http.Request, _ account.User) {
	items := []pluginJSON{}
	if s.Plugins != nil {
		for _, p := range s.Plugins.Loaded() {
			j := pluginJSON{ID: p.ID, Name: p.Name, Version: p.Version, Entry: p.URL(p.Entry), Styles: []string{}}
			for _, css := range p.Styles {
				j.Styles = append(j.Styles, p.URL(css))
			}
			items = append(items, j)
		}
	}
	reply(w, map[string]any{"items": items, "api": plugins.APIVersion})
}

// pluginFile serves a file of a plugin, to signed-in people only: a plugin
// may well describe what is in the library.
func (s *Server) pluginFile(w http.ResponseWriter, r *http.Request, _ account.User) {
	if s.Plugins == nil {
		http.NotFound(w, r)
		return
	}
	name := r.PathValue("file")
	f, err := s.Plugins.Open(r.PathValue("id"), name)
	if err != nil {
		w.Header().Set("Cache-Control", "no-store")
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		http.Error(w, "cannot read the file", http.StatusInternalServerError)
		return
	}
	// A module script must come as JavaScript, and nosniff stops the
	// browser from guessing.
	switch strings.ToLower(path.Ext(name)) {
	case ".js", ".mjs":
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	case ".css":
		w.Header().Set("Content-Type", "text/css; charset=utf-8")
	}
	// Checked with the site each time, so a plugin updated in place is
	// picked up on the next page load; unchanged files answer 304.
	w.Header().Set("Cache-Control", "private, no-cache")
	http.ServeContent(w, r, name, info.ModTime(), f)
}

// pluginStatus is every plugin found, broken ones with the reason, for the
// admin page.
func (s *Server) pluginStatus() map[string]any {
	if s.Plugins == nil {
		return map[string]any{"dir": "", "items": []plugins.Plugin{}}
	}
	return map[string]any{"dir": s.Plugins.Dir(), "items": s.Plugins.List()}
}

// setPluginEnabled turns a plugin on or off for everyone, from the next page
// load on.
func (s *Server) setPluginEnabled(w http.ResponseWriter, r *http.Request, _ account.User) {
	var body struct {
		Enabled *bool `json:"enabled"`
	}
	if s.Plugins == nil {
		fail(w, http.StatusNotFound, "not found")
		return
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<10)).Decode(&body); err != nil || body.Enabled == nil {
		fail(w, http.StatusBadRequest, "send {\"enabled\": true|false}")
		return
	}
	if err := s.Plugins.SetEnabled(r.PathValue("id"), *body.Enabled); err != nil {
		if errors.Is(err, plugins.ErrNotFound) {
			fail(w, http.StatusNotFound, "not found")
			return
		}
		slog.Error("saving the plugin state failed", "err", err)
		fail(w, http.StatusInternalServerError, "could not save")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
