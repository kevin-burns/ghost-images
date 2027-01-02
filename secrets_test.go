package main

import (
	"strings"
	"testing"

	"github.com/kevin-burns/ghost-images/internal/describe"
)

func TestEveryKeyIsRemovedFromTheWebApp(t *testing.T) {
	env := map[string]string{"GHOST_IMAGES_KEY": contentKey}
	for name, p := range describe.Keyed {
		env[p.KeyVariable] = name + strings.Repeat("-7x", 8)
	}
	if len(env) != 5 {
		t.Fatalf("%d keys, want 5", len(env))
	}
	redact := redactor(secrets(func(name string) string { return env[name] })...)
	for name, key := range env {
		if got := redact("a " + key + " b"); got != "a [key] b" {
			t.Errorf("%s: got %q", name, got)
		}
	}
}
