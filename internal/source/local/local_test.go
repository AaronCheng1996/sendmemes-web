package local

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/AaronCheng1996/sendmemes-web/internal/library"
)

func TestLoadReadsNestedAlbums(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"Media/Cats/10.jpg", "Media/Cats/2.jpg", "Media/Cats/cover.png", "Media/Cats/notes.txt", "Clips/a.mp4", "loose.jpg"} {
		file := filepath.Join(root, filepath.FromSlash(name))
		os.MkdirAll(filepath.Dir(file), 0o755)
		os.WriteFile(file, []byte(name), 0o644)
	}
	albums, err := New(root, 0).Load(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(albums) != 2 || albums[0].Path != "Clips" || albums[1].Path != "Media/Cats" {
		t.Fatalf("%+v", albums)
	}
	cats := albums[1]
	var names []string
	for _, m := range cats.Media {
		names = append(names, m.Name)
	}
	if len(names) != 3 || names[0] != "2.jpg" || names[1] != "10.jpg" {
		t.Errorf("files in order: %v", names)
	}
	if cats.Name != "Cats" || cats.CoverID != cats.Media[2].ID {
		t.Errorf("album %q, cover %q", cats.Name, cats.CoverID)
	}
	if clip := albums[0]; clip.CoverID != clip.Media[0].ID || clip.Media[0].Kind != library.Video {
		t.Errorf("an album of videos only: %+v", clip)
	}
}

func TestOpenStaysInsideTheRoot(t *testing.T) {
	root := t.TempDir()
	os.WriteFile(filepath.Join(root, "a.jpg"), []byte("inside"), 0o644)
	src := New(root, 0)
	if _, err := src.Open(t.Context(), library.Media{Ref: "../outside.jpg"}, library.Original, ""); !errors.Is(err, library.ErrNotFound) {
		t.Errorf("escaping the root: %v", err)
	}
	st, err := src.Open(t.Context(), library.Media{Ref: "a.jpg"}, library.Original, "")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Body.Close()
	if b, _ := io.ReadAll(st.Body); string(b) != "inside" || st.Size != 6 {
		t.Errorf("read %q, size %d", b, st.Size)
	}
	if _, err := src.Open(t.Context(), library.Media{Ref: "a.jpg", Kind: library.Image}, library.Thumb, ""); !errors.Is(err, library.ErrNoThumb) {
		t.Errorf("a still has no thumbnail of its own here: %v", err)
	}
}

// A folder has no text read off its pictures, so the app offers no such search.
func TestCannotSearchText(t *testing.T) {
	if _, ok := any(New(t.TempDir(), 0)).(library.Searcher); ok {
		t.Error("the local source claims to search text")
	}
}

// A folder's album.json is listed with its album and sets its display and
// attributes; one that cannot be applied is listed with the reason.
func TestLoadAppliesAlbumJSON(t *testing.T) {
	root := t.TempDir()
	for name, body := range map[string]string{
		"Comic/1.jpg": "x", "Comic/Album.JSON": "\uFEFF" + `{"display":"Reader","attributes":{"spread":{"rtl":true}},"pages":2}`,
		"Broken/1.jpg": "x", "Broken/album.json": `{"attributes":[1]}`,
		"Lonely/album.json": `{}`, // no media, so no album
	} {
		file := filepath.Join(root, filepath.FromSlash(name))
		os.MkdirAll(filepath.Dir(file), 0o755)
		os.WriteFile(file, []byte(body), 0o644)
	}
	src := New(root, 0)
	albums, err := src.Load(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(albums) != 2 {
		t.Fatalf("%+v", albums)
	}
	broken, comic := albums[0], albums[1]
	if comic.Display != "reader" || string(comic.Attributes) != `{"spread":{"rtl":true}}` || len(comic.Files) != 1 || !comic.Files[0].HasContent {
		t.Errorf("comic: %+v", comic)
	}
	if comic.FilesUpdatedAt.IsZero() {
		t.Error("the files are not dated")
	}
	if len(broken.Files) != 1 || broken.Files[0].Error == "" || broken.Attributes != nil {
		t.Errorf("broken: %+v", broken)
	}

	raw, err := src.ReadFile(t.Context(), comic.ID, "album.json")
	if err != nil || string(raw[:1]) != "{" {
		t.Errorf("ReadFile = %q, %v", raw, err)
	}
	if _, err := src.ReadFile(t.Context(), comic.ID, "notes.txt"); !errors.Is(err, library.ErrNotFound) {
		t.Errorf("another name: %v", err)
	}
}
