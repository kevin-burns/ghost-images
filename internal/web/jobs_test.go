package web

import (
	"context"
	"strings"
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

func TestAPanicEndsOnlyTheJob(t *testing.T) {
	j := newJobs(t.Context(), time.Now)
	reason := func(err error) string { return err.Error() }
	for n, do := range []func(context.Context, func(func(*status))) error{
		func(context.Context, func(func(*status))) error { panic("boom") },
		func(context.Context, func(func(*status))) error { return nil },
	} {
		if err := j.start(refreshing, do, reason); err != nil {
			t.Fatalf("job %d: %v", n, err)
		}
		j.group.Wait()
		s, _ := j.current()
		switch {
		case n == 0 && (s.State != failed || len(s.Notes) != 1 || !strings.Contains(s.Notes[0], "boom")):
			t.Errorf("after a panic: %+v", s)
		case n == 1 && s.State != done:
			t.Errorf("the next job: %+v", s)
		}
	}
	if err := j.close(); err != nil {
		t.Fatal(err)
	}
	if err := j.start(refreshing, func(context.Context, func(func(*status))) error { return nil }, reason); err == nil {
		t.Error("work starts after close")
	}
}
