package web

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/kevin-burns/ghost-images/internal/library"
	"github.com/kevin-burns/ghost-images/internal/suggest"
)

const secret = "a-very-secret-key"

// broken is an index that fails, and says a key while it does.
type broken struct {
	Index
	err error
}

func (b broken) Coverage(context.Context) (library.Coverage, error) {
	return library.Coverage{RefreshedAt: time.Now()}, b.err
}
func (broken) State(context.Context) (library.State, error) { return library.State{}, nil }
func (broken) Setting(context.Context, string) (string, error) {
	return "", nil
}
func (broken) Close() error { return nil }

func testServer(t *testing.T, host string, index Index) *Server {
	t.Helper()
	s, err := newServer(t.Context(), Config{
		Open:    func(context.Context, bool) (Index, error) { return index, nil },
		Connect: func() (library.Source, error) { return nil, errors.New("cannot connect with " + secret) },
		Model: func(context.Context, string, string) (suggest.LocatedModel, error) {
			return nil, errors.New("no model")
		},
		Redact: strings.NewReplacer(secret, "[key]").Replace,
		Now:    time.Now,
	}, host, "code")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func get(t *testing.T, s *Server, host, path string) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, path, nil)
	r.Host = host
	s.ServeHTTP(w, r)
	return w
}

func TestNoKeyOnAnErrorPage(t *testing.T) {
	const host = "127.0.0.1:4242"
	for name, tt := range map[string]struct {
		index Index
		path  string
		code  int
	}{
		"a handler": {broken{err: errors.New("read with " + secret)}, "/code/", http.StatusInternalServerError},
		"the form":  {broken{}, "/code/suggest/confirm?model=" + url.QueryEscape("ollama/x"), http.StatusUnprocessableEntity},
	} {
		w := get(t, testServer(t, host, tt.index), host, tt.path)
		if body := w.Body.String(); w.Code != tt.code || strings.Contains(body, secret) || !strings.Contains(body, "[key]") {
			t.Errorf("%s: %d\n%s", name, w.Code, body)
		}
	}
}

// Browsers leave port 80 out of Host.
func TestHostOnPort80(t *testing.T) {
	for _, tt := range []struct {
		served, asked string
		ok            bool
	}{
		{"127.0.0.1:80", "127.0.0.1", true},
		{"127.0.0.1:80", "127.0.0.1:80", true},
		{"127.0.0.1:80", "localhost", false},
		{"127.0.0.1:8080", "127.0.0.1", false},
	} {
		w := get(t, testServer(t, tt.served, broken{}), tt.asked, "/code/refresh")
		if (w.Code == http.StatusOK) != tt.ok {
			t.Errorf("served at %s, Host %s: %d", tt.served, tt.asked, w.Code)
		}
	}
}
