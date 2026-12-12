package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// clean unsets every setting for the test, so the machine's own environment
// cannot change the outcome.
func clean(t *testing.T) {
	t.Helper()
	for _, key := range []string{
		"ADDR", "ADMIN_LINK", "MEDIA_SOURCE", "LOCAL_ROOT", "DEMO_LATENCY", "BOT_URL", "BOT_VIEWER_KEY", "DATA_DIR",
		"CACHE_THUMB_MB", "CACHE_MEDIA_MB", "CACHE_WARM", "SYNC_INTERVAL", "NSFW_FOLDERS", "DAILY_COUNT", "TZ",
	} {
		t.Setenv(key, "")
	}
	t.Setenv("LOCAL_ROOT", t.TempDir())
}

func TestDefaults(t *testing.T) {
	clean(t)
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if c.Addr != "127.0.0.1:8095" || c.Source != "local" || c.ThumbCap != 512<<20 || c.MediaCap != 4096<<20 ||
		c.SyncInterval != 10*time.Minute || c.DailyCount != 30 || c.Location.String() != "Asia/Taipei" || !c.Warm {
		t.Errorf("%+v", c)
	}
	if got := c.CacheDir("thumbs"); got != filepath.Join("data", "cache", "thumbs") {
		t.Errorf("cache dir %q", got)
	}
}

func TestFoldersAreTrimmed(t *testing.T) {
	clean(t)
	t.Setenv("NSFW_FOLDERS", " /Media/Crawler/ ,, Media/Private,")
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(c.NSFWFolders, "|") != "Media/Crawler|Media/Private" {
		t.Errorf("%q", c.NSFWFolders)
	}
}

func TestEveryMistakeIsReported(t *testing.T) {
	clean(t)
	t.Setenv("MEDIA_SOURCE", "bot")
	t.Setenv("SYNC_INTERVAL", "often")
	t.Setenv("CACHE_THUMB_MB", "-1")
	t.Setenv("TZ", "Mars/Olympus")
	t.Setenv("CACHE_WARM", "maybe")
	_, err := Load()
	if err == nil {
		t.Fatal("no error")
	}
	for _, want := range []string{"BOT_URL", "SYNC_INTERVAL", "CACHE_THUMB_MB", "TZ", "CACHE_WARM"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("%q is not mentioned in %v", want, err)
		}
	}
}

func TestDotEnvFillsInWhatTheEnvironmentDoesNot(t *testing.T) {
	file := filepath.Join(t.TempDir(), ".env")
	os.WriteFile(file, []byte("# comment\nSM_TEST_A = \"from file\"\nSM_TEST_B=from file\nnot a setting\n"), 0o600)
	t.Setenv("SM_TEST_A", "")
	os.Unsetenv("SM_TEST_A")
	t.Setenv("SM_TEST_B", "from env")
	if err := loadDotEnv(file); err != nil {
		t.Fatal(err)
	}
	if a, b := os.Getenv("SM_TEST_A"), os.Getenv("SM_TEST_B"); a != "from file" || b != "from env" {
		t.Errorf("a=%q b=%q", a, b)
	}
	if err := loadDotEnv(filepath.Join(t.TempDir(), "missing")); err != nil {
		t.Errorf("a missing file: %v", err)
	}
}
