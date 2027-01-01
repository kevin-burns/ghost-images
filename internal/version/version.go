// Package version says what this build was made from.
package version

import (
	"runtime/debug"
	"strings"
)

// Version is set at build time; see the Makefile and .goreleaser.yaml.
var Version = "dev"

// Build is where a program came from.
type Build struct {
	Version string
	// Commit is the short id of the git commit, with a note if the files had changed since. It
	// is empty if the build does not know it: "go install" of a release records only its version.
	Commit string
	// Source is the address of the source code.
	Source string
}

// Current describes the running program.
func Current() Build {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		info = &debug.BuildInfo{}
	}
	return of(Version, info)
}

func of(version string, info *debug.BuildInfo) Build {
	b := Build{Version: version, Source: "https://github.com/kevin-burns/ghost-images"}
	changed := false
	for _, s := range info.Settings {
		switch s.Key {
		case "vcs.revision":
			b.Commit = s.Value[:min(7, len(s.Value))]
		case "vcs.modified":
			changed = s.Value == "true"
		}
	}
	if b.Commit != "" && changed {
		b.Commit += " with local changes"
	}
	// Go makes up a version from a commit, which says no more than the commit does.
	if m := info.Main.Version; version == "dev" && b.Commit == "" && m != "" && m != "(devel)" {
		b.Version = strings.TrimPrefix(m, "v")
	}
	return b
}

// String gives the version on a line of its own, for scripts, and then the rest.
func (b Build) String() string {
	if b.Commit == "" {
		return b.Version + "\nsource: " + b.Source + "\n"
	}
	return b.Version + "\ncommit: " + b.Commit + "\nsource: " + b.Source + "\n"
}
