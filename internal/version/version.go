// Package version holds the version of this build.
package version

import (
	"runtime/debug"
	"strings"
)

// Version is set at build time; see the Makefile and .goreleaser.yaml.
var Version = "dev"

// Current is the version to show. "go install" sets no Version, but records the one it got.
func Current() string {
	info, ok := debug.ReadBuildInfo()
	if Version != "dev" || !ok {
		return Version
	}
	return of(info.Main.Version)
}

func of(module string) string {
	if module == "" || module == "(devel)" {
		return "dev"
	}
	return strings.TrimPrefix(module, "v")
}
