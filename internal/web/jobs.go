package web

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"
)

// kind is a sort of long work.
type kind string

const (
	refreshing kind = "refresh"
	checking   kind = "broken-images"
	comparing  kind = "duplicates"
	suggesting kind = "suggestions"
	planning   kind = "plan"
	writes     kind = "writing"
)

// name says what work of this kind is doing.
func (k kind) name() string {
	switch k {
	case refreshing:
		return "Reading your site"
	case checking:
		return "Checking for broken images"
	case comparing:
		return "Comparing images"
	case suggesting:
		return "Asking for suggestions"
	case planning:
		return "Reading the posts from your site"
	case writes:
		return "Writing alt texts"
	}
	return string(k)
}

// path is the page of the work.
func (k kind) path() string {
	switch k {
	case refreshing:
		return "/refresh"
	case checking, comparing:
		return "/audits/" + string(k)
	case suggesting:
		return "/suggest/run"
	case planning:
		return "/changes"
	case writes:
		return "/changes/run"
	}
	return "/"
}

type state string

const (
	running  state = "running"
	stopping state = "stopping"
	done     state = "done"
	stopped  state = "stopped"
	failed   state = "failed"
)

const (
	// keptFailures keeps the memory and the pages of a long run small.
	keptFailures = 100
	// enoughToGuess is how many items must be done before the pace says something.
	enoughToGuess = 5
	// closeTimeout is how long work gets to end when the program does.
	closeTimeout = 5 * time.Second
	// writeCloseTimeout is the same for a run that writes. It must finish the post it is at, and
	// learn and record what became of it. Each of those steps has a limit of its own.
	writeCloseTimeout = 4 * time.Minute
)

// failure is an item that work could not deal with.
type failure struct {
	File   string `json:"file"`
	Reason string `json:"reason"`
}

// status is what can be told about a piece of work.
type status struct {
	ID    int
	Kind  kind
	State state
	// Done of Total items. Total is 0 for work that cannot be counted, and until it is known.
	Done, Total int
	Added       int
	Failed      int
	File        string
	// Failures are the latest ones, the newest last.
	Failures []failure
	// Notes say how the work ended.
	Notes []string
	// first and last are when the first and the latest item began.
	first, last time.Time
	Ended       time.Time
}

// Running reports whether the work goes on.
func (s status) Running() bool { return s.State == running || s.State == stopping }

// Name, Path, Line and Left are what the pages show.
func (s status) Name() string { return s.Kind.name() }

// Path is the page of the work.
func (s status) Path() string { return s.Kind.path() }

// Line is the work in one line.
func (s status) Line() string {
	line := s.Kind.name()
	if s.Total > 0 {
		line += fmt.Sprintf(": %d of %d", s.Done, s.Total)
	}
	switch s.State {
	case running:
	case stopping:
		line += ". Stopping"
	case done:
		line += ". Finished"
	case stopped:
		line += ". Stopped"
	case failed:
		line += ". Failed"
	}
	return line
}

// Left is about how long the rest takes, from the pace so far, or "" while that says too little.
func (s status) Left() string {
	if s.State != running || s.Done < enoughToGuess || s.Done >= s.Total {
		return ""
	}
	left := s.last.Sub(s.first) / time.Duration(s.Done) * time.Duration(s.Total-s.Done)
	switch minutes := int(left.Round(time.Minute).Minutes()); {
	case left < time.Minute:
		return "less than a minute left"
	case minutes < 60:
		return fmt.Sprintf("about %d min left", minutes)
	default:
		return fmt.Sprintf("about %d h %d min left", minutes/60, minutes%60)
	}
}

func (s *status) fail(f failure) {
	s.Failed++
	s.Failures = append(s.Failures, f)
	if len(s.Failures) > keptFailures {
		s.Failures = slices.Delete(s.Failures, 0, len(s.Failures)-keptFailures)
	}
}

type job struct {
	status
	cancel context.CancelFunc
}

// jobs runs one piece of work at a time, and remembers how the latest of each kind went.
type jobs struct {
	ctx    context.Context
	cancel context.CancelFunc
	now    func() time.Time
	group  sync.WaitGroup

	mu      sync.Mutex // guards what follows, and the status of every job
	started int
	latest  *job
	of      map[kind]*job
}

func newJobs(ctx context.Context, now func() time.Time) *jobs {
	ctx, cancel := context.WithCancel(ctx)
	return &jobs{ctx: ctx, cancel: cancel, now: now, of: map[kind]*job{}}
}

// busyError means that other work is going on.
type busyError struct{ kind kind }

func (e busyError) Error() string {
	return e.kind.name() + " is still going on, and the app does one thing at a time. Wait for it, or stop it."
}

// start runs do in the background. do reports what it does through update, and its error is
// what the work failed with.
func (j *jobs) start(k kind, do func(ctx context.Context, update func(func(*status))) error, reason func(error) string) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.latest != nil && j.latest.Running() {
		return busyError{j.latest.Kind}
	}
	if err := j.ctx.Err(); err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(j.ctx)
	j.started++
	w := &job{status{ID: j.started, Kind: k, State: running}, cancel}
	j.latest, j.of[k] = w, w
	update := func(change func(*status)) {
		j.mu.Lock()
		defer j.mu.Unlock()
		change(&w.status)
	}
	j.group.Go(func() {
		defer cancel()
		err := recovered(func() error { return do(ctx, update) })
		update(func(s *status) {
			s.Ended = j.now()
			switch {
			case errors.Is(err, context.Canceled) || (err != nil && ctx.Err() != nil):
				s.State = stopped
			case err != nil:
				s.State = failed
				s.Notes = append(s.Notes, reason(err))
			default:
				s.State = done
			}
		})
	})
	return nil
}

var errPanic = errors.New("something went wrong inside Altsheet, so this work ended early")

// recovered runs do, and makes an error of a panic, so that a fault in one piece of work does
// not end the app.
func recovered(do func() error) (err error) {
	defer func() {
		if fault := recover(); fault != nil {
			err = fmt.Errorf("%w: %v", errPanic, fault)
		}
	}()
	return do()
}

// busy returns an error if work is going on.
func (j *jobs) busy() error {
	if s, ok := j.current(); ok && s.Running() {
		return busyError{s.Kind}
	}
	return nil
}

func (j *jobs) stop(id int) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if w := j.latest; w != nil && w.ID == id && w.State == running {
		w.State = stopping
		w.cancel()
	}
}

// current returns the latest work, and last the latest of a kind.
func (j *jobs) current() (status, bool) {
	j.mu.Lock()
	defer j.mu.Unlock()
	return snapshot(j.latest)
}

func (j *jobs) last(k kind) (status, bool) {
	j.mu.Lock()
	defer j.mu.Unlock()
	return snapshot(j.of[k])
}

func snapshot(w *job) (status, bool) {
	if w == nil {
		return status{}, false
	}
	s := w.status
	s.Failures, s.Notes = slices.Clone(s.Failures), slices.Clone(s.Notes)
	return s, true
}

// close stops the work and waits for it, for a limited time.
func (j *jobs) close() error {
	j.mu.Lock() // so that no work starts between its check and the wait below
	j.cancel()
	limit := closeTimeout
	if j.latest != nil && j.latest.Running() && j.latest.Kind == writes {
		limit = writeCloseTimeout
	}
	j.mu.Unlock()
	ended := make(chan struct{})
	go func() {
		j.group.Wait()
		close(ended)
	}()
	select {
	case <-ended:
		return nil
	case <-time.After(limit):
		return errors.New("work that was going on did not stop in time")
	}
}
