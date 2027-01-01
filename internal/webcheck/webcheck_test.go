package webcheck

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kevin-burns/ghost-images/internal/audit"
)

func TestCheck(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		head := r.Method == http.MethodHead
		switch r.URL.Path {
		case "/a.jpg":
			w.Header().Set("Content-Type", "image/jpeg")
		case "/untyped.jpg":
			w.Header().Set("Content-Type", "application/octet-stream")
		case "/moved.jpg":
			http.Redirect(w, r, "/a.jpg", http.StatusMovedPermanently)
		case "/no-head.jpg", "/head-says-404.jpg":
			if head {
				w.WriteHeader(map[string]int{"/no-head.jpg": 405, "/head-says-404.jpg": 404}[r.URL.Path])
				return
			}
			w.Header().Set("Content-Type", "image/jpeg")
		case "/page.jpg":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
		case "/gone.jpg":
			w.WriteHeader(http.StatusGone)
		case "/private.jpg":
			w.WriteHeader(http.StatusForbidden)
		case "/busy.jpg":
			w.WriteHeader(http.StatusServiceUnavailable)
		case "/loop.jpg":
			http.Redirect(w, r, "/loop.jpg", http.StatusFound)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer s.Close()
	closed := httptest.NewServer(http.NotFoundHandler())
	closed.Close()

	c := New()
	for _, tt := range []struct {
		url    string
		want   audit.State
		detail string
	}{
		{s.URL + "/a.jpg", audit.Loads, ""},
		{s.URL + "/untyped.jpg", audit.Loads, ""},
		{s.URL + "/moved.jpg", audit.Loads, ""},
		{s.URL + "/no-head.jpg", audit.Loads, ""},
		{s.URL + "/head-says-404.jpg", audit.Loads, ""},
		{s.URL + "/missing.jpg", audit.Gone, "404"},
		{s.URL + "/gone.jpg", audit.Gone, "410"},
		{s.URL + "/page.jpg", audit.Gone, "web page"},
		{"file:///Users/me/a.jpg", audit.Gone, "not a web address"},
		{"blob:https://b.example/1", audit.Gone, "not a web address"},
		{s.URL + "/private.jpg", audit.Unclear, "403"},
		{s.URL + "/busy.jpg", audit.Unclear, "503"},
		{s.URL + "/loop.jpg", audit.Unclear, "redirect"},
		{closed.URL + "/a.jpg", audit.NoAnswer, "refused"},
	} {
		got, detail := c.Check(t.Context(), tt.url)
		if got != tt.want || !strings.Contains(detail, tt.detail) {
			t.Errorf("%s: got %v %q, want %v %q", tt.url, got, detail, tt.want, tt.detail)
		}
	}
}
