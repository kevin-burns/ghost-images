package webcheck

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kevin-burns/ghost-images/internal/audit"
)

func TestSizeAndDigest(t *testing.T) {
	const body = "the bytes of a picture"
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/a.jpg":
		case "/unsized.jpg": // no length in the headers
			w.Header().Set("Content-Type", "image/jpeg")
			w.(http.Flusher).Flush()
		case "/no-head.jpg":
			if r.Method == http.MethodHead {
				w.WriteHeader(http.StatusMethodNotAllowed)
				return
			}
		case "/page.jpg":
			w.Header().Set("Content-Type", "text/html")
		case "/cut.jpg":
			w.Header().Set("Content-Length", "1000")
		default:
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if w.Header().Get("Content-Type") == "" {
			w.Header().Set("Content-Type", "image/jpeg")
		}
		if r.URL.Path != "/cut.jpg" && r.URL.Path != "/unsized.jpg" {
			w.Header().Set("Content-Length", "22")
		}
		_, _ = w.Write([]byte(body))
	}))
	defer s.Close()
	c := New()
	sum := sha256.Sum256([]byte(body))
	for _, name := range []string{"/a.jpg", "/unsized.jpg", "/no-head.jpg"} {
		if n, err := c.Size(t.Context(), s.URL+name); err != nil || n != int64(len(body)) {
			t.Errorf("%s: size %d, %v", name, n, err)
		}
		if d, err := c.Digest(t.Context(), s.URL+name); err != nil || d != hex.EncodeToString(sum[:]) {
			t.Errorf("%s: digest %q, %v", name, d, err)
		}
	}
	for name, want := range map[string]string{"/missing.jpg": "404", "/page.jpg": "web page"} {
		if _, err := c.Size(t.Context(), s.URL+name); err == nil || !strings.Contains(err.Error(), want) || errors.Is(err, audit.ErrNoAnswer) {
			t.Errorf("%s: size error %v, want %q", name, err, want)
		}
	}
	if d, err := c.Digest(t.Context(), s.URL+"/cut.jpg"); err == nil {
		t.Errorf("half a file has digest %q", d)
	}
	s.Close()
	if _, err := c.Size(t.Context(), s.URL+"/a.jpg"); !errors.Is(err, audit.ErrNoAnswer) {
		t.Errorf("no server: got %v", err)
	}
}

func TestRead(t *testing.T) {
	files := map[string]string{"/a.png": "\x89PNG\x0D\x0A\x1A\x0A rest", "/a.svg": "<svg></svg>", "/big.png": "\x89PNG\x0D\x0A\x1A\x0A" + strings.Repeat("x", maxImage)}
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		content, ok := files[r.URL.Path]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream") // the content decides
		_, _ = w.Write([]byte(content))
	}))
	defer s.Close()
	c := New()
	if got, err := c.Read(t.Context(), s.URL+"/a.png"); err != nil || got.Type != "image/png" || string(got.Data) != files["/a.png"] {
		t.Errorf("got %q, %v", got.Type, err)
	}
	for name, want := range map[string]string{"/a.svg": "only JPEG", "/big.png": "20 MB", "/none.png": "404"} {
		if _, err := c.Read(t.Context(), s.URL+name); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: got %v", name, err)
		}
	}
}
