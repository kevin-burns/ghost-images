// Package web is the local web app: the library, the audits and the review of alt texts. It
// holds no rules about images, and it knows no adapter: main passes them in. It can change the
// site only if it is given an Editor.
package web

import (
	"context"
	"crypto/subtle"
	"embed"
	"errors"
	"html/template"
	"io/fs"
	"net/http"
	"path"
	"strings"
	"sync"
	"time"

	"github.com/kevin-burns/altsheet/internal/audit"
	"github.com/kevin-burns/altsheet/internal/change"
	"github.com/kevin-burns/altsheet/internal/library"
	"github.com/kevin-burns/altsheet/internal/suggest"
	"github.com/kevin-burns/altsheet/internal/version"
)

// Index is an open index, as far as the app uses it.
type Index interface {
	library.Index
	suggest.Store
	suggest.Settings
	change.History
	Coverage(context.Context) (library.Coverage, error)
	WhereUsed(ctx context.Context, imageURL string) ([]library.Placement, error)
	AllUses(context.Context) ([]library.Placement, error)
	Documents(context.Context) ([]library.Document, error)
	Search(ctx context.Context, words string) ([]library.Image, error)
	SetDecorative(ctx context.Context, imageURL string, on bool) error
	Close() error
}

// ErrNoIndex is returned by Config.Open when there is no index and none may be created.
var ErrNoIndex = errors.New("there is no index for this site yet")

// Config is what the app needs from the outside.
type Config struct {
	// Open opens the configured site's index, and creates it only if create is set.
	Open func(ctx context.Context, create bool) (Index, error)
	// Connect returns the configured site, to read from.
	Connect func() (library.Source, error)
	// Planner reads posts as they are stored, to plan a change. cards allows the alt text in
	// HTML and Markdown cards to change.
	Planner func(cards bool) (change.Reader, error)
	// Editor is like Planner, and can also write. It is nil unless the owner started the app with
	// permission to write, and then the app has no route that writes.
	Editor func(cards bool) (change.Writer, error)
	// Model returns a model by provider and name.
	Model func(ctx context.Context, provider, name string) (suggest.LocatedModel, error)
	// Images reads images to show to a model.
	Images suggest.Files
	// Checker finds out whether an image loads.
	Checker audit.Checker
	// Files reads image files.
	Files audit.Files
	// Storage names the storage an upload is in, or returns "" for any other image.
	Storage func(imageURL string) string
	// Thumbnail returns the address of a small copy of an image, or the address as it is.
	Thumbnail func(imageURL string) string
	// Redact removes keys from the text of an error before it is shown.
	Redact func(string) string
	// Tell says something to the owner where the app was started, if it is set.
	Tell func(string)
	Now  func() time.Time
	// Build is shown at the foot of every page.
	Build version.Build
}

const (
	// maxForm is far more than any form of the app.
	maxForm = 64 << 10
	// policy lets a page use only what the app itself serves, and pictures from anywhere,
	// because they are where the blog has them.
	policy = "default-src 'none'; script-src 'self'; style-src 'self'; img-src http: https:; " +
		"connect-src 'self'; form-action 'self'; base-uri 'none'; frame-ancestors 'none'"
)

//go:embed assets
var assets embed.FS

// Server serves the app to who has the code of this launch.
type Server struct {
	cfg Config
	// host is the only Host that is answered. Every path of the app starts with prefix, which
	// is "/" and the code.
	host, prefix string
	pages        map[string]*template.Template
	handler      http.Handler
	jobs         *jobs
	checks       checks

	mu    sync.Mutex // guards index
	index Index

	changeMu sync.Mutex // guards change
	change   changing
}

// newServer prepares the app to be served at host, such as 127.0.0.1:4242, under the code.
// Work that it starts ends with ctx.
func newServer(ctx context.Context, cfg Config, host, code string) (*Server, error) {
	files, err := fs.Sub(assets, "assets")
	if err != nil {
		return nil, err
	}
	s := &Server{cfg: cfg, host: host, prefix: "/" + code, jobs: newJobs(ctx, cfg.Now)}
	s.pages = s.parsePages()

	mux := http.NewServeMux()
	// Each file has its own route, so that there is no listing and no path from a request.
	for _, name := range []string{"app.css", "app.js"} {
		mux.HandleFunc("GET /assets/"+name, func(w http.ResponseWriter, r *http.Request) {
			http.ServeFileFS(w, r, files, name)
		})
	}
	mux.HandleFunc("GET /{$}", s.page(s.libraryPage))
	mux.HandleFunc("GET /image", s.page(s.imagePage))
	mux.HandleFunc("POST /image/decorative", s.page(s.markDecorative))
	mux.HandleFunc("GET /refresh", s.page(s.refreshPage))
	mux.HandleFunc("POST /refresh", s.page(s.startRefresh))
	mux.HandleFunc("GET /audits", s.page(s.auditsPage))
	mux.HandleFunc("GET /audits/{audit}", s.page(s.auditPage))
	mux.HandleFunc("POST /audits/{audit}/check", s.page(s.startCheck))
	mux.HandleFunc("GET /review", s.page(s.reviewPage))
	mux.HandleFunc("GET /review/all", s.page(s.suggestionsPage))
	mux.HandleFunc("POST /review/shortcuts", s.page(s.setShortcuts))
	mux.HandleFunc("POST /review/{id}", s.page(s.decide))
	mux.HandleFunc("GET /suggest", s.page(s.suggestPage))
	mux.HandleFunc("GET /suggest/confirm", s.page(s.confirmPage))
	mux.HandleFunc("POST /suggest/start", s.page(s.startSuggest))
	mux.HandleFunc("GET /suggest/run", s.page(s.runPage))
	mux.HandleFunc("GET /changes", s.page(s.changesPage))
	mux.HandleFunc("POST /changes/read", s.page(s.startPlan))
	mux.HandleFunc("POST /changes/options", s.page(s.setOption))
	mux.HandleFunc("GET /history", s.page(s.historyPage))
	mux.HandleFunc("GET /history/{id}/copy", s.copyPage)
	if cfg.Editor != nil {
		mux.HandleFunc("GET /changes/confirm", s.page(s.confirmWrite))
		mux.HandleFunc("POST /changes/write", s.page(s.startWrite))
		mux.HandleFunc("GET /changes/run", s.page(s.writePage))
		mux.HandleFunc("GET /history/{id}/undo", s.page(s.undoPage))
		mux.HandleFunc("POST /history/{id}/undo", s.page(s.startUndo))
	}
	mux.HandleFunc("POST /look", s.page(s.setLook))
	mux.HandleFunc("GET /work/status", s.workStatus)
	mux.HandleFunc("POST /work/stop", s.stopWork)
	s.handler = http.StripPrefix(s.prefix, http.NewCrossOriginProtection().Handler(mux))
	return s, nil
}

// ServeHTTP answers only the exact address, and only under the code of this launch.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Content-Security-Policy", policy)
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "no-store")
	if !s.isHost(r.Host) { // stops a name that was made to point at this computer
		http.Error(w, "This is not the address of the app.", http.StatusForbidden)
		return
	}
	code, rest, slash := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/")
	if !s.knows(code) { // a missing code and a wrong one get the same answer
		http.Error(w, "Open the app with the address that altsheet serve printed.", http.StatusForbidden)
		return
	}
	if !slash {
		http.Redirect(w, r, s.prefix+"/", http.StatusSeeOther)
		return
	}
	// The mux answers a path that is not tidy with a redirect that leaves out the code.
	if strings.HasPrefix(rest, "/") || rest != "" && path.Clean("/"+rest) != "/"+strings.TrimSuffix(rest, "/") {
		http.NotFound(w, r)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxForm)
	s.handler.ServeHTTP(w, r)
}

// isHost reports whether a Host header names the app. A browser leaves port 80 out of it.
func (s *Server) isHost(host string) bool {
	if short, ok := strings.CutSuffix(s.host, ":80"); ok && host == short {
		return true
	}
	return host == s.host
}

func (s *Server) knows(code string) bool {
	return subtle.ConstantTimeCompare([]byte("/"+code), []byte(s.prefix)) == 1
}

// open returns the index. It is opened once, and kept until Close.
func (s *Server) open(ctx context.Context, create bool) (Index, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.index == nil {
		idx, err := s.cfg.Open(ctx, create)
		if err != nil {
			return nil, err
		}
		s.index = idx
	}
	return s.index, nil
}

// Close stops the work and closes the index.
func (s *Server) Close() error {
	err := s.jobs.close()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.index != nil {
		err = errors.Join(err, s.index.Close())
		s.index = nil
	}
	return err
}

// reason is the text of an error as it can be shown.
func (s *Server) reason(err error) string { return s.cfg.Redact(err.Error()) }
