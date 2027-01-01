package ghost

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Ghost stores an upload twice: a processed file under its own name, at most 2000 pixels wide,
// and the untouched file with _o added to the name.
func TestOriginal(t *testing.T) {
	const dir = "/content/images/2026/10/"
	files := map[string]bool{dir + "a_o.jpg": true, dir + "old_o-2.jpg": true, dir + "new-3_o.jpg": true, dir + "new_o-3.jpg": true, dir + "sp ace_o.jpg": true}
	s := serve(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodHead || r.Header.Get("Authorization") != "" || r.URL.RawQuery != "" {
			t.Errorf("%s with query %t and key %t: want a plain HEAD", r.Method, r.URL.RawQuery != "", r.Header.Get("Authorization") != "")
		}
		switch {
		case files[r.URL.Path]:
			w.Header().Set("Content-Type", "image/jpeg")
		case strings.Contains(r.URL.Path, "page_o"): // some servers answer everything with a page
			w.Header().Set("Content-Type", "text/html")
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})
	c := connect(t, s.URL, adminKey)
	for name, want := range map[string]string{
		"a.jpg":        "a_o.jpg",
		"old-2.jpg":    "old_o-2.jpg", // the name older versions of Ghost used
		"new-3.jpg":    "new-3_o.jpg", // the current name wins
		"sp%20ace.jpg": "sp%20ace_o.jpg",
		"icon.svg":     "icon.svg", // stored once
		"page.jpg":     "page.jpg",
	} {
		got, err := c.Original(t.Context(), s.URL+dir+name)
		if err != nil || got != s.URL+dir+want {
			t.Errorf("%s: got %q, %v; want %s", name, got, err, want)
		}
	}
}

func TestOriginalOfAnImageGhostDoesNotStore(t *testing.T) {
	s := serve(t, func(http.ResponseWriter, *http.Request) { t.Error("asked another site") })
	got, err := connect(t, s.URL, adminKey).Original(t.Context(), s.URL+"/photos/a.jpg")
	if err != nil || got != s.URL+"/photos/a.jpg" {
		t.Errorf("got %q, %v", got, err)
	}
}

func TestOriginalIsUnknownWhenTheSiteDoesNotSay(t *testing.T) {
	closed := httptest.NewServer(http.NotFoundHandler())
	closed.Close()
	urls := []string{closed.URL}
	for _, code := range []int{http.StatusForbidden, http.StatusTooManyRequests, http.StatusBadGateway, http.StatusFound} {
		urls = append(urls, serve(t, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Location", "https://login.example/")
			w.WriteHeader(code)
		}).URL)
	}
	for _, u := range urls {
		if got, err := connect(t, u, adminKey).Original(t.Context(), u+"/content/images/a.jpg"); err == nil {
			t.Errorf("want an error, got %q", got)
		}
	}
}

func TestStorageOf(t *testing.T) {
	for in, want := range map[string]string{
		"https://blog.example/content/images/2026/10/a.jpg":                "https://blog.example",
		"https://storage.ghost.io/c/ab/cd/id/content/images/2026/10/a.jpg": "https://storage.ghost.io/c/ab/cd/id",
		"https://photos.example/a.jpg":                                     "",
	} {
		if got := StorageOf(in); got != want {
			t.Errorf("StorageOf(%q) = %q, want %q", in, got, want)
		}
	}
}
