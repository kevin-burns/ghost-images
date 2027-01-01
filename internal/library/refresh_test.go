package library_test

import (
	"context"
	"errors"
	"iter"
	"maps"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/kevin-burns/ghost-images/internal/library"
)

var t0 = time.Date(2026, 10, 12, 8, 0, 0, 0, time.UTC)

func post(id string, at time.Time) library.Document {
	return library.Document{ID: id, Kind: library.KindPost, UpdatedAt: at}
}

type site struct {
	address string
	all     bool
	docs    []library.Document
	gone    string // listed, but missing when it is fetched
	fail    error  // returned after the first document
	fetched []string

	originals map[string]string // an image that is not here cannot be checked
	mu        sync.Mutex
	checked   []string
}

func (s *site) Original(_ context.Context, imageURL string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.checked = append(s.checked, imageURL)
	if o, ok := s.originals[imageURL]; ok {
		return o, nil
	}
	return "", errors.New("no answer")
}

func (s *site) Site() string         { return s.address }
func (s *site) SeesEverything() bool { return s.all }
func (s *site) List(context.Context) ([]library.Stamp, error) {
	var out []library.Stamp
	for _, d := range s.docs {
		out = append(out, library.Stamp{Ref: d.Ref(), UpdatedAt: d.UpdatedAt})
	}
	return out, nil
}

func (s *site) Documents(_ context.Context, refs []library.Ref) iter.Seq2[library.Document, error] {
	return func(yield func(library.Document, error) bool) {
		for _, d := range s.docs {
			if !slices.Contains(refs, d.Ref()) || d.ID == s.gone {
				continue
			}
			s.fetched = append(s.fetched, d.ID)
			if !yield(d, nil) {
				return
			}
			if s.fail != nil {
				yield(library.Document{}, s.fail)
				return
			}
		}
	}
}

type memory struct {
	state     library.State
	applied   int
	originals map[string]string
}

func (m *memory) Images(context.Context) ([]library.Image, error) {
	var out []library.Image
	for u, o := range m.originals {
		out = append(out, library.Image{URL: u, Original: o})
	}
	return out, nil
}

func (m *memory) SetOriginals(_ context.Context, found map[string]string) error {
	maps.Copy(m.originals, found)
	return nil
}

func (m *memory) State(context.Context) (library.State, error) { return m.state, nil }
func (m *memory) Apply(_ context.Context, u library.Update) error {
	m.applied++
	docs := maps.Clone(m.state.Documents)
	if docs == nil {
		docs = map[library.Ref]time.Time{}
	}
	for _, r := range u.Remove {
		delete(docs, r)
	}
	for _, d := range u.Put {
		docs[d.Ref()] = d.UpdatedAt
	}
	m.state = library.State{Site: u.Site, SeesEverything: u.SeesEverything, RefreshedAt: u.At, Documents: docs}
	return nil
}

func refresh(t *testing.T, s *site, m *memory, full bool) library.Result {
	t.Helper()
	s.fetched = nil
	res, err := library.Refresh(t.Context(), s, m, full, t0)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func TestRefreshFetchesOnlyWhatChanged(t *testing.T) {
	s := &site{address: "https://b.example", all: true, docs: []library.Document{post("1", t0), post("2", t0), post("3", t0)}}
	m := &memory{}
	if got, want := refresh(t, s, m, false), (library.Result{Added: 3}); got != want {
		t.Errorf("first refresh: got %+v, want %+v", got, want)
	}

	// 1 is edited, 2 stays, 3 is deleted, 4 is new.
	s.docs = []library.Document{post("1", t0.Add(time.Hour)), post("2", t0), post("4", t0)}
	if got, want := refresh(t, s, m, false), (library.Result{Added: 1, Updated: 1, Removed: 1, Unchanged: 1}); got != want {
		t.Errorf("second refresh: got %+v, want %+v", got, want)
	}
	if !slices.Equal(s.fetched, []string{"1", "4"}) {
		t.Errorf("fetched %v, want only 1 and 4", s.fetched)
	}
	if _, ok := m.state.Documents[library.Ref{Kind: library.KindPost, ID: "3"}]; ok {
		t.Error("the deleted post is still in the index")
	}
}

// A post restored from a backup can carry an older time than the one we have.
func TestRefreshFetchesAnOlderTimestampToo(t *testing.T) {
	s := &site{all: true, docs: []library.Document{post("1", t0)}}
	m := &memory{}
	refresh(t, s, m, false)
	s.docs = []library.Document{post("1", t0.Add(-time.Hour))}
	if got := refresh(t, s, m, false); got.Updated != 1 {
		t.Errorf("got %+v, want one update", got)
	}
}

func TestRefreshReadsEverythingAgain(t *testing.T) {
	for name, change := range map[string]func(*site) bool{
		"when asked to":          func(*site) bool { return true },
		"when the key sees less": func(s *site) bool { s.all = false; return false },
	} {
		t.Run(name, func(t *testing.T) {
			s := &site{all: true, docs: []library.Document{post("1", t0), post("2", t0)}}
			m := &memory{}
			refresh(t, s, m, false)
			if got := refresh(t, s, m, change(s)); got.Updated != 2 || len(s.fetched) != 2 {
				t.Errorf("got %+v, fetched %v", got, s.fetched)
			}
		})
	}
}

func TestAFailedRefreshLeavesTheIndexAlone(t *testing.T) {
	boom := errors.New("boom")
	for name, s := range map[string]*site{
		"the site stops answering":       {all: true, fail: boom, docs: []library.Document{post("1", t0), post("2", t0)}},
		"a post vanishes while it reads": {all: true, gone: "2", docs: []library.Document{post("1", t0), post("2", t0)}},
	} {
		t.Run(name, func(t *testing.T) {
			m := &memory{}
			if _, err := library.Refresh(t.Context(), s, m, false, t0); err == nil {
				t.Error("want an error")
			}
			if m.applied != 0 {
				t.Error("the index was changed")
			}
		})
	}
}

func TestRefreshRefusesAnotherSitesIndex(t *testing.T) {
	m := &memory{}
	refresh(t, &site{address: "https://a.example"}, m, false)
	if _, err := library.Refresh(t.Context(), &site{address: "https://b.example"}, m, true, t0); err == nil {
		t.Error("want an error")
	}
}

// Site settings have no time of change, so nothing would show that they changed.
func TestWhatHasNoTimeIsAlwaysReadAndOnlyArticlesAreCounted(t *testing.T) {
	settings := library.Document{ID: "site", Kind: library.KindSite}
	tag := library.Document{ID: "t", Kind: library.KindTag, UpdatedAt: t0}
	s, m := &site{docs: []library.Document{post("1", t0), tag, settings}}, &memory{}
	if got := refresh(t, s, m, false); got != (library.Result{Added: 1}) {
		t.Errorf("first: %+v", got)
	}
	s.fetched, s.docs = nil, []library.Document{post("1", t0), settings}
	if got := refresh(t, s, m, false); got != (library.Result{Unchanged: 1}) || !slices.Equal(s.fetched, []string{"site"}) {
		t.Errorf("second: %+v, fetched %v", got, s.fetched)
	}
	if _, kept := m.state.Documents[tag.Ref()]; kept {
		t.Error("the deleted tag is still there")
	}
}

func TestUnusedNeedsACompleteRead(t *testing.T) {
	for _, tt := range []struct {
		c    library.Coverage
		want bool
	}{
		{library.Coverage{}, false},
		{library.Coverage{RefreshedAt: t0, SeesEverything: true, BeyondPosts: true, Documents: 3}, true},
		{library.Coverage{RefreshedAt: t0, SeesEverything: true, BeyondPosts: true, Documents: 3, Unread: 1}, false},
		{library.Coverage{RefreshedAt: t0, SeesEverything: true, BeyondPosts: true, Documents: 3, NotRead: "newsletters"}, false},
		{library.Coverage{RefreshedAt: t0, SeesEverything: true, Documents: 3}, false}, // by a version that read only posts
		{library.Coverage{RefreshedAt: t0, BeyondPosts: true, Documents: 3}, false},
	} {
		if got := tt.c.ProvesUnused(); got != tt.want {
			t.Errorf("%+v: got %t", tt.c, got)
		}
	}
}

func TestOriginalsAreLookedUpOnceAndRetriedAfterAFailure(t *testing.T) {
	s := &site{originals: map[string]string{"a": "a_o"}}
	m := &memory{originals: map[string]string{"a": "", "b": ""}}
	refresh(t, s, m, false)
	if want := map[string]string{"a": "a_o", "b": ""}; !maps.Equal(m.originals, want) {
		t.Errorf("got %v, want %v", m.originals, want)
	}
	s.checked, s.originals["b"] = nil, "b"
	refresh(t, s, m, false)
	if !slices.Equal(s.checked, []string{"b"}) || m.originals["b"] != "b" {
		t.Errorf("checked %v, now %v", s.checked, m.originals)
	}
	s.checked = nil
	refresh(t, s, m, true)
	if len(s.checked) != 2 {
		t.Errorf("a full refresh checked %v, want both", s.checked)
	}
}

// If images cannot be fetched at all, a large site must not wait for every one to time out.
func TestLookingForOriginalsGivesUp(t *testing.T) {
	s, m := &site{}, &memory{originals: map[string]string{}}
	for i := range 1000 {
		m.originals[strconv.Itoa(i)] = ""
	}
	refresh(t, s, m, false)
	if len(s.checked) > 100 {
		t.Errorf("tried %d images that all failed", len(s.checked))
	}
}

type faultySite struct{ *site }

func (faultySite) Original(context.Context, string) (string, error) { panic("fault") }

// A fault while originals are looked up reaches the caller, which can then recover.
func TestRefreshPassesAPanicToItsCaller(t *testing.T) {
	defer func() {
		if p := recover(); p != "fault" {
			t.Errorf("recovered %v", p)
		}
	}()
	s := faultySite{&site{address: "https://b.example"}}
	_, _ = library.Refresh(t.Context(), s, &memory{originals: map[string]string{"https://b.example/a.png": ""}}, false, t0)
}
