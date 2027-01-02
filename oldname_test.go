package main

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

// Altsheet was called ghost-images. Settings and an index from then still work.
func TestSettingsWithTheOldNames(t *testing.T) {
	env := map[string]string{"GHOST_IMAGES_URL": "old", "GHOST_IMAGES_WRITE": "1", "ALTSHEET_WRITE": "0", "GHOST_IMAGES_KEY": contentKey, "HOME": "h"}
	getenv := withOldNames(func(name string) string { return env[name] })
	for name, want := range map[string]string{"ALTSHEET_URL": "old", "ALTSHEET_WRITE": "0", "ALTSHEET_KEY": contentKey, "HOME": "h", "ALTSHEET_OLLAMA_URL": ""} {
		if got := getenv(name); got != want {
			t.Errorf("%s: got %q, want %q", name, got, want)
		}
	}
}

func TestAnIndexFromTheOldNameIsStillUsed(t *testing.T) {
	b := newBlog(t, first)
	b.ok(t, "refresh")
	b.ok(t, "decorative", desk)
	now, old := filepath.Join(b.data, "altsheet"), filepath.Join(b.data, "ghost-images")
	if err := os.Rename(now, old); err != nil {
		t.Fatal(err)
	}
	contains(t, b.ok(t, "decorative"), desk)
	contains(t, b.ok(t, "refresh"), "0 added")
	if _, err := os.Stat(now); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a second index was made: %v", err)
	}

	// Once there is an index with the new name, that one is used.
	if err := os.Rename(old, now); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(old, 0o700); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(now)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if err := os.WriteFile(filepath.Join(old, e.Name()), []byte("not an index"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	contains(t, b.ok(t, "decorative"), desk)
}
