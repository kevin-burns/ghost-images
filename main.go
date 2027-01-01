// Command ghost-images is a command-line image library and audit for Ghost sites.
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
	"time"

	"github.com/kevin-burns/ghost-images/internal/change"
	"github.com/kevin-burns/ghost-images/internal/cli"
	"github.com/kevin-burns/ghost-images/internal/describe"
	"github.com/kevin-burns/ghost-images/internal/ghost"
	"github.com/kevin-burns/ghost-images/internal/index"
	"github.com/kevin-burns/ghost-images/internal/library"
	"github.com/kevin-burns/ghost-images/internal/suggest"
	"github.com/kevin-burns/ghost-images/internal/webcheck"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	code := run(ctx, os.Args[1:], os.Getenv, os.Stdin, os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}

// run connects the adapters. It is the only place that knows them all.
func run(ctx context.Context, args []string, getenv func(string) string, stdin io.Reader, stdout, stderr io.Writer) int {
	web := webcheck.New()
	return cli.App{
		Connect: func() (library.Source, error) {
			key, err := apiKey(getenv)
			if err != nil {
				return nil, err
			}
			client, err := ghost.Connect(getenv("GHOST_IMAGES_URL"), key)
			if err != nil {
				return nil, fmt.Errorf("GHOST_IMAGES_URL: %w", err)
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
		Checker: web,
		Files:   web,
		Images:  web,
		Model: func(ctx context.Context, provider, name string) (suggest.LocatedModel, error) {
			if provider == "mistral" {
				m, err := describe.Mistral(describe.MistralURL, getenv("MISTRAL_API_KEY"), name)
				if err != nil {
					return nil, err
				}
				return m, nil
			}
			m, err := describe.Ollama(ctx, cmp.Or(getenv("GHOST_IMAGES_OLLAMA_URL"), "http://127.0.0.1:11434"), name)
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
			r, err := ghost.NewReader(getenv("GHOST_IMAGES_URL"), key, cards)
			if err != nil {
				return nil, err
			}
			return r, nil
		},
		// Without the setting, nothing that can write is made.
		Editor: func(cards bool) (change.Writer, error) {
			if getenv("GHOST_IMAGES_WRITE") != "1" {
				return nil, errors.New("writing to your site is locked; set GHOST_IMAGES_WRITE=1 to allow it")
			}
			key, err := apiKey(getenv)
			if err != nil {
				return nil, err
			}
			e, err := ghost.NewEditor(getenv("GHOST_IMAGES_URL"), key, cards)
			if err != nil {
				return nil, err
			}
			return e, nil
		},
		Now:    time.Now,
		Stdin:  stdin,
		Stdout: stdout,
		Stderr: stderr,
	}.Run(ctx, args)
}

func apiKey(getenv func(string) string) (ghost.Key, error) {
	text := getenv("GHOST_IMAGES_KEY")
	if text == "" {
		return ghost.Key{}, errors.New("set GHOST_IMAGES_KEY to a Ghost API key")
	}
	key, err := ghost.ParseKey(text)
	if err != nil {
		return ghost.Key{}, fmt.Errorf("GHOST_IMAGES_KEY: %w", err)
	}
	return key, nil
}

var notInFileName = regexp.MustCompile(`[^a-z0-9.-]+`)

// indexPath is one file for each site. Two addresses that give the same name are still told
// apart, because the index records its site and refuses another.
func indexPath(getenv func(string) string) (string, error) {
	site, err := url.Parse(strings.TrimSpace(getenv("GHOST_IMAGES_URL")))
	if err != nil || site.Host == "" {
		return "", errors.New("set GHOST_IMAGES_URL to the address of your site, for example https://blog.example")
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
	return filepath.Join(dir, "ghost-images", name+".db"), nil
}
