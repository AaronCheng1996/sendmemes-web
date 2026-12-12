package push

import (
	"cmp"
	"fmt"
	"net/url"
	"slices"
	"strings"

	"github.com/AaronCheng1996/sendmemes-web/internal/library"
)

// Message is what the service worker shows. It is written by the server, in
// the device's language, because the service worker has no translations.
type Message struct {
	Title string `json:"title"`
	Body  string `json:"body"`
	URL   string `json:"url"` // a path on the site
}

// compose describes the changes one device may hear of, or reports that there
// are none. NSFW albums count only when nsfw is set, and even then they are
// never named: a notification shows on a locked screen.
func compose(changes []library.Change, lang string, nsfw bool) (Message, bool) {
	w := wordsFor(lang)
	var safe []library.Change
	nsfwFiles, nsfwAlbums := 0, 0
	var nsfwOnly string // the album, when there is exactly one
	for _, c := range changes {
		if len(c.Media) == 0 {
			continue // an album with nothing in it yet is no news
		}
		switch {
		case !c.Album.NSFW:
			safe = append(safe, c)
		case nsfw:
			nsfwFiles += len(c.Media)
			nsfwAlbums++
			nsfwOnly = c.Album.ID
		}
	}

	var m Message
	switch {
	case len(safe) == 1:
		c := safe[0]
		m.URL = "/album/" + url.PathEscape(c.Album.ID)
		if c.New {
			m.Title, m.Body = w.newAlbum(short(c.Album.Name)), w.files(len(c.Media))
		} else {
			m.Title, m.Body = short(c.Album.Name), w.newFiles(len(c.Media))
		}
	case len(safe) > 1:
		slices.SortStableFunc(safe, func(a, b library.Change) int { return cmp.Compare(len(b.Media), len(a.Media)) })
		names := make([]string, 0, 3)
		total := 0
		for i, c := range safe {
			total += len(c.Media)
			if i < 3 {
				names = append(names, short(c.Album.Name))
			}
		}
		m.URL = "/albums?sort=recent"
		m.Title, m.Body = w.inAlbums(total, len(safe)), w.names(names, len(safe))
	case nsfwFiles > 0:
		m.URL = "/albums?room=nsfw&sort=recent"
		if nsfwAlbums == 1 {
			m.URL = "/album/" + url.PathEscape(nsfwOnly)
		}
		return Message{Title: w.nsfwFiles(nsfwFiles), Body: w.inNAlbums(nsfwAlbums), URL: m.URL}, true
	default:
		return Message{}, false
	}
	if nsfwFiles > 0 {
		m.Body += w.plusNSFW(nsfwFiles)
	}
	return m, true
}

// testMessage is what "Send a test" shows.
func testMessage(lang string) Message {
	w := wordsFor(lang)
	return Message{Title: w.testTitle, Body: w.testBody, URL: "/settings"}
}

// short keeps an album's name to what fits on a notification's line.
func short(name string) string {
	r := []rune(name)
	if len(r) <= 40 {
		return name
	}
	return string(r[:39]) + "…"
}

type words struct {
	newAlbum  func(name string) string
	files     func(n int) string
	newFiles  func(n int) string
	inAlbums  func(files, albums int) string
	names     func(names []string, albums int) string
	nsfwFiles func(n int) string
	inNAlbums func(albums int) string
	plusNSFW  func(n int) string
	testTitle string
	testBody  string
}

func wordsFor(lang string) *words {
	if lang == "zh" {
		return &chinese
	}
	return &english
}

func plural(n int, one, many string) string {
	if n == 1 {
		return fmt.Sprintf(one, n)
	}
	return fmt.Sprintf(many, n)
}

var english = words{
	newAlbum: func(name string) string { return "New album: " + name },
	files:    func(n int) string { return plural(n, "%d file", "%d files") },
	newFiles: func(n int) string { return plural(n, "%d new file", "%d new files") },
	inAlbums: func(files, albums int) string {
		return plural(files, "%d new file", "%d new files") + fmt.Sprintf(" in %d albums", albums)
	},
	names: func(names []string, albums int) string {
		if more := albums - len(names); more > 0 {
			return strings.Join(names, ", ") + fmt.Sprintf(" and %d more", more)
		}
		return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
	},
	nsfwFiles: func(n int) string { return plural(n, "%d new NSFW file", "%d new NSFW files") },
	inNAlbums: func(albums int) string { return plural(albums, "In %d album", "In %d albums") },
	plusNSFW:  func(n int) string { return plural(n, ", plus %d NSFW file", ", plus %d NSFW files") },
	testTitle: "Notifications are on",
	testBody:  "New albums and files will show up here.",
}

var chinese = words{
	newAlbum: func(name string) string { return "新相簿：" + name },
	files:    func(n int) string { return fmt.Sprintf("%d 個檔案", n) },
	newFiles: func(n int) string { return fmt.Sprintf("新增 %d 個檔案", n) },
	inAlbums: func(files, albums int) string {
		return fmt.Sprintf("%d 本相簿新增了 %d 個檔案", albums, files)
	},
	names: func(names []string, albums int) string {
		if albums > len(names) {
			return strings.Join(names, "、") + fmt.Sprintf(" 等 %d 本", albums)
		}
		return strings.Join(names, "、")
	},
	nsfwFiles: func(n int) string { return fmt.Sprintf("%d 個新的 NSFW 檔案", n) },
	inNAlbums: func(albums int) string { return fmt.Sprintf("在 %d 本相簿中", albums) },
	plusNSFW:  func(n int) string { return fmt.Sprintf("，另有 %d 個 NSFW 檔案", n) },
	testTitle: "通知已開啟",
	testBody:  "有新相簿或新檔案時會通知你。",
}
