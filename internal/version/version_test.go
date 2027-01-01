package version

import (
	"runtime/debug"
	"testing"
)

func TestOf(t *testing.T) {
	const from = "\nsource: https://github.com/kevin-burns/ghost-images\n"
	git := func(modified string) []debug.BuildSetting {
		return []debug.BuildSetting{{Key: "vcs.revision", Value: "78a5de425ba55291"}, {Key: "vcs.modified", Value: modified}}
	}
	for _, tt := range []struct {
		name, set, module string
		settings          []debug.BuildSetting
		want              string
	}{
		{"nothing known", "dev", "", nil, "dev" + from},
		{"not a release", "dev", "(devel)", git("true"), "dev\ncommit: 78a5de4 with local changes" + from},
		{"from a clone", "dev", "v0.1.1-0.20270101230232-78a5de425ba5", git("false"), "dev\ncommit: 78a5de4" + from},
		{"go install", "dev", "v0.1.0", nil, "0.1.0" + from},
		{"release", "0.1.0", "v0.1.0", git("false"), "0.1.0\ncommit: 78a5de4" + from},
	} {
		t.Run(tt.name, func(t *testing.T) {
			info := &debug.BuildInfo{Main: debug.Module{Version: tt.module}, Settings: tt.settings}
			if got := of(tt.set, info).String(); got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}
