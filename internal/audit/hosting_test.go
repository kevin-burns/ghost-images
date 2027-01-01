package audit

import (
	"context"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/kevin-burns/ghost-images/internal/library"
)

func at(doc, url string, role library.Role) library.Placement {
	return library.Placement{Document: library.Document{ID: doc, URL: "https://www.blog.example/" + doc + "/"}, Use: library.ImageUse{URL: url, Role: role}}
}

func urls(images []ImageFinding) []string {
	var out []string
	for _, i := range images {
		out = append(out, i.URL)
	}
	return out
}

func storage(u string) string {
	if before, _, ok := strings.Cut(u, "/content/images/"); ok {
		return before
	}
	return ""
}

func TestExternal(t *testing.T) {
	const (
		own    = "https://blog.example/content/images/a.jpg"
		theme  = "https://blog.example/assets/a.jpg"
		hosted = "https://storage.example/c/1/content/images/"
		other  = "https://storage.example/c/2/content/images/a.jpg"
		photo  = "https://photos.example/b.jpg"
	)
	for _, tt := range []struct {
		name string
		uses []library.Placement
		want []string
	}{
		{"on the site itself", []library.Placement{at("1", own, library.RoleContent), at("1", theme, library.RoleContent)}, nil},
		{"on another site", []library.Placement{at("1", own, library.RoleContent), at("1", photo, library.RoleFeature)}, []string{photo}},
		// A hosted blog keeps its uploads on a server shared with other blogs.
		{"where the blog keeps its uploads", []library.Placement{
			at("1", hosted+"a.jpg", library.RoleContent), at("2", hosted+"b.jpg", library.RoleFeature), at("2", other, library.RoleContent),
		}, []string{other}},
		{"a link preview is not the author's choice", []library.Placement{at("1", photo, library.RoleLinkPreview)}, nil},
		{"once for each image", []library.Placement{at("1", photo, library.RoleContent), at("2", photo, library.RoleContent)}, []string{photo}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r := External(tt.uses, storage)
			if got := urls(r.Images); !slices.Equal(got, tt.want) {
				t.Errorf("got %v, want %v", got, tt.want)
			}
		})
	}
	r := External([]library.Placement{at("1", photo, library.RoleContent), at("2", photo, library.RoleContent)}, storage)
	if r.Checked != 1 || r.Images[0].Detail != "photos.example" || len(r.Images[0].Uses) != 2 {
		t.Errorf("got %+v", r)
	}
}

type web struct {
	states map[string]State
	mu     sync.Mutex
	asked  []string
}

func (w *web) Check(_ context.Context, u string) (State, string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.asked = append(w.asked, u)
	return w.states[u], "why"
}

func TestBroken(t *testing.T) {
	w := &web{states: map[string]State{"https://a/ok": Loads, "https://a/gone": Gone, "https://b/refused": Unclear, "https://c/x": NoSuchServer}}
	r, err := Broken(t.Context(), w, []library.Placement{
		at("1", "https://a/ok", library.RoleContent), at("1", "https://a/gone", library.RoleContent), at("2", "https://a/gone", library.RoleOpenGraph),
		at("2", "https://b/refused", library.RoleContent), at("3", "https://c/x", library.RoleLinkPreview),
	})
	if err != nil {
		t.Fatal(err)
	}
	if r.Checked != 4 || len(w.asked) != 4 {
		t.Errorf("checked %d, asked %v: want each image once", r.Checked, w.asked)
	}
	if got := urls(r.Broken); !reflect.DeepEqual(got, []string{"https://a/gone", "https://c/x"}) {
		t.Errorf("broken: %v", got)
	}
	if got := urls(r.Unknown); !reflect.DeepEqual(got, []string{"https://b/refused"}) {
		t.Errorf("unknown: %v", got)
	}
	if f := r.Broken[0]; len(f.Uses) != 2 || f.Detail != "why" {
		t.Errorf("got %+v", f)
	}
}

// Without a network every name lookup fails. That says nothing about the images.
func TestNothingIsBrokenWhenThisComputerIsOffline(t *testing.T) {
	w := &web{states: map[string]State{"https://a/1": NoSuchServer, "https://b/2": NoSuchServer}}
	r, err := Broken(t.Context(), w, []library.Placement{at("1", "https://a/1", library.RoleContent), at("1", "https://b/2", library.RoleContent)})
	if err != nil || len(r.Broken) != 0 || len(r.Unknown) != 2 {
		t.Errorf("got %+v, %v", r, err)
	}
}

func TestAServerThatDoesNotAnswerIsNotAskedForEveryImage(t *testing.T) {
	w := &web{states: map[string]State{"https://up/a": Loads}}
	uses := []library.Placement{at("1", "https://up/a", library.RoleContent)}
	for i := range 200 {
		u := fmt.Sprintf("https://down/%d", i)
		w.states[u] = NoAnswer
		uses = append(uses, at("1", u, library.RoleContent))
	}
	r, err := Broken(t.Context(), w, uses)
	if err != nil || len(r.Unknown) != 200 || len(w.asked) > 20 {
		t.Errorf("unknown %d, asked %d, %v", len(r.Unknown), len(w.asked), err)
	}
}

func TestBrokenStopsWhenCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Broken(ctx, &web{}, []library.Placement{at("1", "https://a/1", library.RoleContent)}); err == nil {
		t.Error("want an error, not a report")
	}
}

type faulty struct{}

func (faulty) Check(context.Context, string) (State, string) { panic("fault") }

// A fault in one of the checks at once reaches the caller, which can then recover.
func TestBrokenPassesAPanicToItsCaller(t *testing.T) {
	defer func() {
		if p := recover(); p != "fault" {
			t.Errorf("recovered %v", p)
		}
	}()
	_, _ = Broken(t.Context(), faulty{}, []library.Placement{{Use: library.ImageUse{URL: "https://b.example/a.png"}}})
}
