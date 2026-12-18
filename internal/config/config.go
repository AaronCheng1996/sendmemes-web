// Package config reads settings from the environment, and from a .env file in
// the working directory for anything the environment does not set.
package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata" // the container image has no zone database
)

// Config is everything that can be set. See .env.example.
type Config struct {
	Addr string
	// AdminLink asks for a fresh invitation to become an admin, for when
	// nobody can sign in as one any more.
	AdminLink bool

	Source      string // "local" or "bot"
	LocalRoot   string
	DemoLatency time.Duration
	BotURL      string
	BotKey      string

	DataDir string
	// PluginsDir holds the web app's plugins, a folder each.
	PluginsDir string
	ThumbCap   int64 // bytes
	MediaCap   int64 // bytes
	// Warm is whether to fetch the day's picks and album covers into the
	// cache before anyone asks for them.
	Warm         bool
	SyncInterval time.Duration
	// EventPoll is how often the bot's event feed is read, so its changes
	// show up without waiting for SyncInterval; zero turns that off.
	EventPoll   time.Duration
	NSFWFolders []string
	// Push is whether devices may ask to be told of new albums. PushContact
	// is how push services may reach whoever runs the site.
	Push        bool
	PushContact string

	DailyCount int
	Location   *time.Location
}

// CacheDir is where cached files live.
func (c Config) CacheDir(pool string) string { return filepath.Join(c.DataDir, "cache", pool) }

// Load reads and checks the configuration.
func Load() (Config, error) {
	if err := loadDotEnv(".env"); err != nil {
		return Config{}, err
	}
	var errs []error
	duration := func(key, def string) time.Duration {
		d, err := time.ParseDuration(get(key, def))
		if err != nil || d < 0 {
			errs = append(errs, fmt.Errorf("%s must be a duration such as 10m", key))
		}
		return d
	}
	boolean := func(key, def string) bool {
		b, err := strconv.ParseBool(get(key, def))
		if err != nil {
			errs = append(errs, fmt.Errorf("%s must be true or false", key))
		}
		return b
	}
	number := func(key, def string) int64 {
		n, err := strconv.ParseInt(get(key, def), 10, 64)
		if err != nil || n <= 0 {
			errs = append(errs, fmt.Errorf("%s must be a positive whole number", key))
		}
		return n
	}

	c := Config{
		Addr:         get("ADDR", "127.0.0.1:8095"),
		AdminLink:    get("ADMIN_LINK", "") != "",
		Source:       strings.ToLower(get("MEDIA_SOURCE", "local")),
		LocalRoot:    get("LOCAL_ROOT", "demo-media"),
		DemoLatency:  duration("DEMO_LATENCY", "0s"),
		BotURL:       get("BOT_URL", ""),
		BotKey:       get("BOT_VIEWER_KEY", ""),
		DataDir:      get("DATA_DIR", "data"),
		ThumbCap:     number("CACHE_THUMB_MB", "512") << 20,
		MediaCap:     number("CACHE_MEDIA_MB", "4096") << 20,
		Warm:         boolean("CACHE_WARM", "true"),
		SyncInterval: duration("SYNC_INTERVAL", "10m"),
		EventPoll:    duration("EVENT_POLL_INTERVAL", "30s"),
		NSFWFolders:  list("NSFW_FOLDERS"),
		Push:         boolean("PUSH", "true"),
		PushContact:  get("PUSH_CONTACT", ""),
		DailyCount:   int(number("DAILY_COUNT", "30")),
	}
	c.PluginsDir = get("PLUGINS_DIR", filepath.Join(c.DataDir, "plugins"))
	if c.SyncInterval < time.Second {
		errs = append(errs, errors.New("SYNC_INTERVAL must be at least 1s"))
	}
	switch c.Source {
	case "local":
		if info, err := os.Stat(c.LocalRoot); err != nil || !info.IsDir() {
			errs = append(errs, fmt.Errorf("LOCAL_ROOT %q is not a folder", c.LocalRoot))
		}
	case "bot":
		if c.BotURL == "" || c.BotKey == "" {
			errs = append(errs, errors.New("MEDIA_SOURCE=bot needs BOT_URL and BOT_VIEWER_KEY"))
		}
	default:
		errs = append(errs, fmt.Errorf("MEDIA_SOURCE must be local or bot, not %q", c.Source))
	}
	var err error
	if c.Location, err = time.LoadLocation(get("TZ", "Asia/Taipei")); err != nil {
		errs = append(errs, fmt.Errorf("TZ: %w", err))
	}
	return c, errors.Join(errs...)
}

func get(key, def string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return def
}

// list reads comma-separated folder paths.
func list(key string) []string {
	var out []string
	for part := range strings.SplitSeq(get(key, ""), ",") {
		if part = strings.Trim(strings.TrimSpace(part), "/"); part != "" {
			out = append(out, part)
		}
	}
	return out
}

func loadDotEnv(file string) error {
	raw, err := os.ReadFile(file)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	for line := range strings.Lines(string(raw)) {
		key, value, ok := strings.Cut(strings.TrimSpace(line), "=")
		key = strings.TrimSpace(key)
		if !ok || strings.HasPrefix(key, "#") {
			continue
		}
		if _, set := os.LookupEnv(key); !set {
			os.Setenv(key, strings.Trim(strings.TrimSpace(value), `"'`))
		}
	}
	return nil
}
