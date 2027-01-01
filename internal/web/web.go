// Package web is the local web app: the library, the audits and the review of alt texts. It
// holds no rules about images, and it knows no adapter: main passes them in. It is given nothing
// that can change the site.
package web

import (
	"context"
	"crypto/subtle"
	"embed"
	"errors"
	"io/fs"
	"net/http"
	"sync"
	"time"

	"github.com/kevin-burns/ghost-images/internal/audit"
	"github.com/kevin-burns/ghost-images/internal/library"
	"github.com/kevin-burns/ghost-images/internal/suggest"
)

// Index is an open index, as far as the app uses it.
type Index interface {
	library.Index
	suggest.Store
	suggest.Settings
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
	Now    func() time.Time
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

// Server serves the app to the one browser that has the token.
type Server struct {
	cfg Config
	// host is the only Host that is answered, and cookie names the cookie, which has the port
	// in it because cookies are shared between the ports of one host.
	host, cookie, token string
	handler             http.Handler
	jobs                *jobs
	checks              checks

	mu    sync.Mutex // guards index
	index Index
}

// New prepares the app to be served at host, such as 127.0.0.1:4242. Work that it starts ends
// with ctx.
func New(ctx context.Context, cfg Config, host, port, token string) (*Server, error) {
	files, err := fs.Sub(assets, "assets")
	if err != nil {
		return nil, err
	}
	s := &Server{cfg: cfg, host: host, cookie: "ghost-images-" + port, token: token, jobs: newJobs(ctx, cfg.Now)}

	mux := http.NewServeMux()
	mux.Handle("GET /assets/", http.StripPrefix("/assets/", http.FileServerFS(files)))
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
	mux.HandleFunc("POST /review/{id}", s.page(s.decide))
	mux.HandleFunc("GET /suggest", s.page(s.suggestPage))
	mux.HandleFunc("GET /suggest/confirm", s.page(s.confirmPage))
	mux.HandleFunc("POST /suggest/start", s.page(s.startSuggest))
	mux.HandleFunc("GET /suggest/run", s.page(s.runPage))
	mux.HandleFunc("GET /work/status", s.workStatus)
	mux.HandleFunc("POST /work/stop", s.stopWork)
	s.handler = http.NewCrossOriginProtection().Handler(mux)
	return s, nil
}

// ServeHTTP answers only the exact address, and only with the token of this launch.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Content-Security-Policy", policy)
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "no-store")
	if r.Host != s.host { // stops a name that was made to point at this computer
		http.Error(w, "This is not the address of the app.", http.StatusForbidden)
		return
	}
	if r.Method == http.MethodGet && r.URL.Query().Has("token") {
		if !s.knows(r.URL.Query().Get("token")) {
			refuse(w)
			return
		}
		// Without Secure: the app is plain HTTP on this computer only, and Safari drops a Secure
		// cookie there. It is written as a header because gosec G124 accepts nothing but a
		// Secure http.Cookie.
		w.Header().Set("Set-Cookie", s.cookie+"="+s.token+"; Path=/; HttpOnly; SameSite=Strict")
		// Always to the front page: a path from the request could name another server.
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	if c, err := r.Cookie(s.cookie); err != nil || !s.knows(c.Value) {
		refuse(w)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxForm)
	s.handler.ServeHTTP(w, r)
}

func (s *Server) knows(token string) bool {
	return subtle.ConstantTimeCompare([]byte(token), []byte(s.token)) == 1
}

func refuse(w http.ResponseWriter) {
	http.Error(w, "Open the app with the address that ghost-images serve printed.", http.StatusForbidden)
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
