// Command altsheet is a command-line image library and audit for Ghost sites.
package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/kevin-burns/altsheet/internal/change"
	"github.com/kevin-burns/altsheet/internal/cli"
	"github.com/kevin-burns/altsheet/internal/describe"
	"github.com/kevin-burns/altsheet/internal/ghost"
	"github.com/kevin-burns/altsheet/internal/index"
	"github.com/kevin-burns/altsheet/internal/library"
	"github.com/kevin-burns/altsheet/internal/suggest"
	"github.com/kevin-burns/altsheet/internal/version"
	"github.com/kevin-burns/altsheet/internal/web"
	"github.com/kevin-burns/altsheet/internal/webcheck"
)

func main() {
	// A terminal that is closed, or a system that shuts down, must not cut a write off either.
	ends := []os.Signal{os.Interrupt, syscall.SIGTERM}
	if !signal.Ignored(syscall.SIGHUP) { // nohup has it ignored
		ends = append(ends, syscall.SIGHUP)
	}
	ctx, stop := signal.NotifyContext(context.Background(), ends...)
	code := run(ctx, os.Args[1:], os.Getenv, os.Stdin, os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}

// run connects the adapters. It is the only place that knows them all.
func run(ctx context.Context, args []string, getenv func(string) string, stdin io.Reader, stdout, stderr io.Writer) int {
	getenv = withOldNames(getenv)
	files := webcheck.New()
	app := cli.App{
		Connect: func() (library.Source, error) {
			key, err := apiKey(getenv)
			if err != nil {
				return nil, err
			}
			client, err := ghost.Connect(getenv("ALTSHEET_URL"), key)
			if err != nil {
				return nil, fmt.Errorf("ALTSHEET_URL: %w", err)
			}
			return client, nil
		},
		Open: func(ctx context.Context, create bool) (cli.Index, error) {
			path, err := indexPath(getenv)
			if err != nil {
				return nil, err
			}
			if !create {
				if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
					return nil, cli.ErrNoIndex
				}
			}
			idx, err := index.Open(ctx, path)
			if err != nil {
				return nil, err
			}
			return idx, nil
		},
		Upload:  ghost.UploadURL,
		Storage: ghost.StorageOf,
		Checker: files,
		Files:   files,
		Images:  files,
		Model: func(ctx context.Context, provider, name string) (suggest.LocatedModel, error) {
			if p, ok := describe.Keyed[provider]; ok {
				m, err := p.Model(getenv(p.KeyVariable), name)
				if err != nil {
					return nil, err
				}
				return m, nil
			}
			m, err := describe.Ollama(ctx, cmp.Or(getenv("ALTSHEET_OLLAMA_URL"), "http://127.0.0.1:11434"), name)
			if err != nil {
				return nil, err
			}
			return m, nil
		},
		Planner: func(cards bool) (change.Reader, error) {
			key, err := apiKey(getenv)
			if err != nil {
				return nil, err
			}
			r, err := ghost.NewReader(getenv("ALTSHEET_URL"), key, cards)
			if err != nil {
				return nil, err
			}
			return r, nil
		},
		// Without the setting, nothing that can write is made.
		Editor: func(cards bool) (change.Writer, error) {
			if getenv("ALTSHEET_WRITE") != "1" {
				return nil, errors.New("writing to your site is locked; set ALTSHEET_WRITE=1 to allow it")
			}
			return editor(getenv, cards)
		},
		Now:    time.Now,
		Stdin:  stdin,
		Stdout: stdout,
		Stderr: stderr,
	}
	app.Serve = func(ctx context.Context, port int, write bool, ready func(string)) error {
		cfg := webConfig(app, getenv)
		// The app has its own permission, given on the command line at each start. Without it,
		// the app gets nothing that can write.
		if write {
			cfg.Editor = func(cards bool) (change.Writer, error) { return editor(getenv, cards) }
			if _, err := cfg.Editor(false); err != nil { // better said here than on a page
				return err
			}
		}
		return web.Run(ctx, cfg, port, ready)
	}
	return app.Run(ctx, args)
}

func editor(getenv func(string) string, cards bool) (change.Writer, error) {
	key, err := apiKey(getenv)
	if err != nil {
		return nil, err
	}
	e, err := ghost.NewEditor(getenv("ALTSHEET_URL"), key, cards)
	if err != nil {
		return nil, err
	}
	return e, nil
}

// withOldNames also reads the settings by the names they had when Altsheet was ghost-images. A
// setting with the new name wins.
func withOldNames(getenv func(string) string) func(string) string {
	return func(name string) string {
		value := getenv(name)
		if rest, ours := strings.CutPrefix(name, "ALTSHEET_"); ours && value == "" {
			return getenv("GHOST_IMAGES_" + rest)
		}
		return value
	}
}

// secrets are the values that must not reach a browser.
func secrets(getenv func(string) string) []string {
	keys := []string{getenv("ALTSHEET_KEY")}
	for _, p := range describe.Keyed {
		keys = append(keys, getenv(p.KeyVariable))
	}
	return keys
}

// webConfig gives the web app what the commands have, but nothing that can write to the site.
func webConfig(app cli.App, getenv func(string) string) web.Config {
	return web.Config{
		Open: func(ctx context.Context, create bool) (web.Index, error) {
			idx, err := app.Open(ctx, create)
			if errors.Is(err, cli.ErrNoIndex) {
				return nil, web.ErrNoIndex
			}
			if err != nil {
				return nil, err
			}
			return idx, nil
		},
		Connect:   app.Connect,
		Planner:   app.Planner,
		Model:     app.Model,
		Images:    app.Images,
		Checker:   app.Checker,
		Files:     app.Files,
		Storage:   app.Storage,
		Build:     version.Current(),
		Thumbnail: ghost.Thumbnail,
		Redact:    redactor(secrets(getenv)...),
		Tell:      func(text string) { _, _ = fmt.Fprintln(app.Stderr, text) },
		Now:       app.Now,
	}
}

// redactor removes the keys from a text. The adapters do that already; this is a second guard
// before anything reaches a browser.
func redactor(keys ...string) func(string) string {
	var pairs []string
	for _, key := range keys {
		// As ghost.ParseKey reads it: a key set from a file often ends in a line break.
		key = strings.TrimSpace(key)
		// An Admin API key is an id and a secret, and the secret alone is enough to sign with.
		_, secret, _ := strings.Cut(key, ":")
		for _, s := range []string{key, secret} {
			if s != "" {
				pairs = append(pairs, s, "[key]")
			}
		}
	}
	return strings.NewReplacer(pairs...).Replace
}

func apiKey(getenv func(string) string) (ghost.Key, error) {
	text := getenv("ALTSHEET_KEY")
	if text == "" {
		return ghost.Key{}, errors.New("set ALTSHEET_KEY to a Ghost API key")
	}
	key, err := ghost.ParseKey(text)
	if err != nil {
		return ghost.Key{}, fmt.Errorf("ALTSHEET_KEY: %w", err)
	}
	return key, nil
}

var notInFileName = regexp.MustCompile(`[^a-z0-9.-]+`)

// indexPath is one file for each site. Two addresses that give the same name are still told
// apart, because the index records its site and refuses another.
func indexPath(getenv func(string) string) (string, error) {
	site, err := url.Parse(strings.TrimSpace(getenv("ALTSHEET_URL")))
	if err != nil || site.Host == "" {
		return "", errors.New("set ALTSHEET_URL to the address of your site, for example https://blog.example")
	}
	dir := getenv("XDG_DATA_HOME")
	if runtime.GOOS == "windows" {
		dir = getenv("LOCALAPPDATA")
	}
	if !filepath.IsAbs(dir) {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("find a place for the index: %w", err)
		}
		dir = filepath.Join(home, ".local", "share")
	}
	name := notInFileName.ReplaceAllString(strings.ToLower(site.Host+strings.TrimRight(site.Path, "/")), "_")
	path := filepath.Join(dir, "altsheet", name+".db")
	// An index from before the name changed stays where it is: it holds accepted texts and the
	// copies that undo needs, and another process may have it open.
	old := filepath.Join(dir, "ghost-images", name+".db")
	if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
		if _, err := os.Stat(old); err == nil {
			return old, nil
		}
	}
	return path, nil
}
