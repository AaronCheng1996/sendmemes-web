// Package plugins finds the site's plugins: folders of JavaScript, each
// described by a plugin.json, that the web app loads to show albums in its own
// way. Whoever runs the site installs them, so they are trusted code; the
// page's content policy still keeps them to files served from this site.
package plugins

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/AaronCheng1996/sendmemes-web/internal/atomicfile"
)

// APIVersion is the plugin API this site offers. A plugin written for a newer
// one is listed with an error rather than loaded.
const APIVersion = 1

// manifestName is the file that makes a folder a plugin.
const manifestName = "plugin.json"

// rescanAfter is how long a scan is trusted: a plugin added, changed or
// removed shows up within it, without a restart.
const rescanAfter = 5 * time.Second

// idPattern is the bot's own rule for a renderer id, so a plugin's id can be
// an album's display as it is.
var idPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)

// Manifest is a plugin's plugin.json.
type Manifest struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Version     string `json:"version"`
	Description string `json:"description,omitempty"`
	// Entry is the ES module to import, relative to the plugin's folder. Its
	// default export is called with the plugin API.
	Entry string `json:"entry"`
	// Styles are stylesheets to add to the page, relative to the folder.
	Styles []string `json:"styles,omitempty"`
	// API is the plugin API version it was written for; 0 means 1.
	API int `json:"api,omitempty"`
}

// Plugin is one folder found in the plugins directory.
type Plugin struct {
	Manifest
	// Folder is the folder's name, which need not be the id.
	Folder string `json:"folder"`
	// Error says why the plugin is not loaded; empty when it is.
	Error string `json:"error,omitempty"`
	// Disabled is set when an admin turned it off.
	Disabled bool `json:"disabled,omitempty"`
}

// Loaded reports whether the web app should load it.
func (p *Plugin) Loaded() bool { return p.Error == "" && !p.Disabled }

// URL is where a file of the plugin is served.
func (p *Plugin) URL(file string) string { return "/plugins/" + p.ID + "/" + file }

// Registry lists the plugins in a folder, scanning it again when the last
// scan is a few seconds old.
type Registry struct {
	dir   string
	state string // where the ids of turned-off plugins are kept; "" keeps them in memory
	now   func() time.Time

	mu       sync.Mutex
	scanned  time.Time
	list     []Plugin
	disabled map[string]bool
}

// New makes a registry for the plugins in dir. A dir that does not exist
// simply holds none. Which plugins an admin turned off is kept in state, a
// file outside dir, since dir may well be mounted read-only.
func New(dir, state string) *Registry {
	r := &Registry{dir: dir, state: state, now: time.Now, disabled: map[string]bool{}}
	if raw, err := os.ReadFile(state); err == nil {
		var saved stateFile
		if json.Unmarshal(raw, &saved) == nil {
			for _, id := range saved.Disabled {
				r.disabled[id] = true
			}
		}
	}
	return r
}

type stateFile struct {
	Disabled []string `json:"disabled"`
}

// SetEnabled turns a plugin on or off, by id. It takes effect on the next
// page load; an id that is not installed is remembered all the same, so a
// plugin turned off stays off while it is being replaced.
func (r *Registry) SetEnabled(id string, on bool) error {
	if !idPattern.MatchString(id) {
		return ErrNotFound
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	was := r.disabled[id]
	if on {
		delete(r.disabled, id)
	} else {
		r.disabled[id] = true
	}
	if err := r.saveState(); err != nil {
		if was {
			r.disabled[id] = true
		} else {
			delete(r.disabled, id)
		}
		return err
	}
	r.list = nil // rescan, to mark it
	return nil
}

func (r *Registry) saveState() error {
	if r.state == "" {
		return nil
	}
	ids := make([]string, 0, len(r.disabled))
	for id := range r.disabled {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	raw, err := json.Marshal(stateFile{Disabled: ids})
	if err != nil {
		return err
	}
	if err := atomicfile.Write(r.state, raw); err != nil {
		return fmt.Errorf("save plugin state: %w", err)
	}
	return nil
}

// Dir is the folder plugins are installed in.
func (r *Registry) Dir() string { return r.dir }

// List returns every plugin found, the broken ones with their Error.
func (r *Registry) List() []Plugin {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.list == nil || r.now().Sub(r.scanned) >= rescanAfter {
		r.list = scan(r.dir)
		for i := range r.list {
			r.list[i].Disabled = r.list[i].Error == "" && r.disabled[r.list[i].ID]
		}
		r.scanned = r.now()
	}
	return slices.Clone(r.list)
}

// Loaded returns the plugins the web app should load.
func (r *Registry) Loaded() []Plugin {
	var out []Plugin
	for _, p := range r.List() {
		if p.Loaded() {
			out = append(out, p)
		}
	}
	return out
}

// ErrNotFound is a plugin or file that is not there, or may not be served.
var ErrNotFound = errors.New("not found")

// Open opens a file of a loaded plugin. name is slash-separated and relative
// to the plugin's folder; it cannot reach outside it, and hidden files are
// never served.
func (r *Registry) Open(id, name string) (*os.File, error) {
	loaded := r.Loaded()
	idx := slices.IndexFunc(loaded, func(p Plugin) bool { return p.ID == id })
	if idx < 0 || !safeName(name) {
		return nil, ErrNotFound
	}
	root, err := os.OpenRoot(filepath.Join(r.dir, loaded[idx].Folder))
	if err != nil {
		return nil, ErrNotFound
	}
	defer root.Close()
	f, err := root.Open(filepath.FromSlash(name))
	if err != nil {
		return nil, ErrNotFound
	}
	if info, err := f.Stat(); err != nil || info.IsDir() {
		f.Close()
		return nil, ErrNotFound
	}
	return f, nil
}

// safeName accepts a clean relative path with no hidden parts.
func safeName(name string) bool {
	if name == "" || path.Clean(name) != name || path.IsAbs(name) {
		return false
	}
	for part := range strings.SplitSeq(name, "/") {
		if part == "" || part == ".." || strings.HasPrefix(part, ".") {
			return false
		}
	}
	return true
}

// scan reads every plugin folder in dir, in name order.
func scan(dir string) []Plugin {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return []Plugin{}
	}
	out := []Plugin{}
	seen := map[string]string{} // id -> folder
	for _, e := range entries {
		if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		folder := filepath.Join(dir, e.Name())
		if _, err := os.Stat(filepath.Join(folder, manifestName)); errors.Is(err, fs.ErrNotExist) {
			continue // not a plugin: notes, a backup, an unpacked archive
		}
		p := read(folder)
		p.Folder = e.Name()
		if p.Error == "" {
			if other, dup := seen[p.ID]; dup {
				p.Error = fmt.Sprintf("the id %q is already used by the plugin in %q", p.ID, other)
			} else {
				seen[p.ID] = p.Folder
			}
		}
		out = append(out, p)
	}
	return out
}

// read loads and checks one plugin's manifest.
func read(folder string) Plugin {
	raw, err := os.ReadFile(filepath.Join(folder, manifestName))
	if err != nil {
		return Plugin{Error: "cannot read " + manifestName + ": " + err.Error()}
	}
	var m Manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return Plugin{Error: manifestName + " is not valid JSON: " + err.Error()}
	}
	p := Plugin{Manifest: m}
	if p.Name == "" {
		p.Name = p.ID
	}
	p.Error = check(folder, &m)
	return p
}

// check says what is wrong with a manifest, or "".
func check(folder string, m *Manifest) string {
	switch {
	case !idPattern.MatchString(m.ID):
		return fmt.Sprintf("id %q must be lower-case letters, digits, '.', '_' or '-', starting with a letter or digit", m.ID)
	case m.API > APIVersion:
		return fmt.Sprintf("written for plugin API %d; this site offers %d", m.API, APIVersion)
	case m.API < 0:
		return "api must be a positive version"
	}
	if msg := checkFile(folder, "entry", m.Entry, ".js", ".mjs"); msg != "" {
		return msg
	}
	for _, s := range m.Styles {
		if msg := checkFile(folder, "style", s, ".css"); msg != "" {
			return msg
		}
	}
	return ""
}

func checkFile(folder, what, name string, exts ...string) string {
	if !safeName(name) {
		return fmt.Sprintf("%s %q must be a path inside the plugin's folder", what, name)
	}
	if !slices.Contains(exts, strings.ToLower(path.Ext(name))) {
		return fmt.Sprintf("%s %q must end in %s", what, name, strings.Join(exts, " or "))
	}
	if info, err := os.Stat(filepath.Join(folder, filepath.FromSlash(name))); err != nil || info.IsDir() {
		return fmt.Sprintf("%s %q is not in the plugin's folder", what, name)
	}
	return ""
}
