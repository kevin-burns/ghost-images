package version

import "testing"

func TestOf(t *testing.T) {
	for module, want := range map[string]string{"": "dev", "(devel)": "dev", "v0.1.0": "0.1.0"} {
		if got := of(module); got != want {
			t.Errorf("of(%q) = %q, want %q", module, got, want)
		}
	}
}
