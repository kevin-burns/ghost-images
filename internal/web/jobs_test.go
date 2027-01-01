package web

import (
	"testing"
	"time"
)

func TestTimeLeft(t *testing.T) {
	start := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	for _, tt := range []struct {
		done, total int
		took        time.Duration
		want        string
	}{
		{0, 100, 0, ""},
		{4, 100, time.Minute, ""}, // too few to say
		{5, 100, 5 * time.Second, "about 2 min left"},
		{10, 15, 20 * time.Second, "less than a minute left"},
		{10, 1000, 100 * time.Second, "about 2 h 45 min left"},
		{100, 100, time.Minute, ""},
	} {
		s := status{State: running, Done: tt.done, Total: tt.total, first: start, last: start.Add(tt.took)}
		if got := s.Left(); got != tt.want {
			t.Errorf("%d of %d after %s: %q, want %q", tt.done, tt.total, tt.took, got, tt.want)
		}
	}
}

func TestFailuresAreLimited(t *testing.T) {
	var s status
	for range keptFailures + 5 {
		s.fail(failure{File: "a"})
	}
	if s.Failed != keptFailures+5 || len(s.Failures) != keptFailures {
		t.Errorf("%d failures, %d kept", s.Failed, len(s.Failures))
	}
}
