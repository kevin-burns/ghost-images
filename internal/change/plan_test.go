package change

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kevin-burns/ghost-images/internal/library"
)

var t0 = time.Date(2026, 10, 12, 8, 30, 0, 0, time.UTC)

const feature, content = library.RoleFeature, library.RoleContent

func use(url, alt string, role library.Role) library.ImageUse {
	return library.ImageUse{URL: url, Alt: alt, Role: role}
}

func ref(id string) library.Ref { return library.Ref{Kind: library.KindPost, ID: id} }

// post is a published post whose uses can all be edited.
func post(id string, images ...library.ImageUse) Post {
	return Post{
		Document: library.Document{ID: id, Kind: library.KindPost, Title: "T" + id, URL: "u" + id, Status: "published", UpdatedAt: t0, Images: images},
		Editable: slices.Clone(images),
		Raw:      []byte("raw " + id),
	}
}

// card adds a use that cannot be edited.
func card(p Post, u library.ImageUse) Post {
	p.Images = append(p.Images, u)
	return p
}

// wish is an accepted text for the use of a post, as a refresh saw the post.
func wish(p Post, u library.ImageUse, text string) Wish {
	d := p.Document
	d.Images = nil
	return Wish{library.Placement{Document: d, Use: u}, text}
}

func edit(url, old, new string) Edit { return Edit{Image: url, Role: content, Old: old, New: new} }

// site plays the CMS.
type site struct {
	posts map[library.Ref]Post
	reads []string
	// readErr is the error of a read, by its number from 1.
	readErr map[int]error
}

func newSite(posts ...Post) *site {
	s := &site{posts: map[library.Ref]Post{}, readErr: map[int]error{}}
	for _, p := range posts {
		s.posts[p.Ref()] = p
	}
	return s
}

func (s *site) Read(ctx context.Context, r library.Ref) (Post, error) {
	s.reads = append(s.reads, r.ID)
	if err := cmpErr(ctx.Err(), s.readErr[len(s.reads)]); err != nil {
		return Post{}, err
	}
	p, ok := s.posts[r]
	if !ok {
		return Post{}, ErrGone
	}
	p.Images, p.Editable = slices.Clone(p.Images), slices.Clone(p.Editable)
	return p, nil
}

func cmpErr(errs ...error) error {
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
}

func TestPlanLeavesOut(t *testing.T) {
	a := use("a", "", content)
	weak := use("a", "image", content)
	changed := post("1", a)
	changed.UpdatedAt = t0.Add(time.Second)
	page := post("1", a)
	page.Kind = library.KindPage
	for _, tt := range []struct {
		name    string
		site    []Post
		wish    Wish
		replace bool
		want    string
	}{
		{"gone", nil, wish(post("1", a), a, "A"), false, "the post is no longer on the site"},
		{"a page that is gone", nil, wish(page, a, "A"), false, "the page is no longer on the site"},
		{"changed since the refresh", []Post{changed}, wish(post("1", a), a, "A"), false, "changed since the last refresh; run refresh"},
		{"another alt text", []Post{post("1", use("a", "new", content))}, wish(post("1", a), a, "A"), false, "no longer has the alt text"},
		{"another role", []Post{post("1", use("a", "", feature))}, wish(post("1", a), a, "A"), false, "no longer has the alt text"},
		{"only in a card", []Post{card(post("1"), a)}, wish(post("1", a), a, "A"), false, "HTML or Markdown card"},
		{"weak, without replace", []Post{post("1", weak)}, wish(post("1", weak), weak, "A"), false, "replacing was not asked for"},
		{"no text", []Post{post("1", a)}, wish(post("1", a), a, ""), false, "no new text"},
		{"the same text", []Post{post("1", weak)}, wish(post("1", weak), weak, "image"), true, "has this alt text already"},
		{"a text the image has already", []Post{post("1", a, use("a", "A", content))}, wish(post("1", a), a, "A"), false, "could not be told apart"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Plan(t.Context(), newSite(tt.site...), []Wish{tt.wish}, tt.replace)
			if err != nil || len(got) != 1 || len(got[0].Edits) != 0 || len(got[0].Left) != 1 {
				t.Fatalf("got %+v, %v", got, err)
			}
			if l := got[0].Left[0]; l.Use != tt.wish.Placement.Use || !strings.Contains(l.Reason, tt.want) || l.InCard != (tt.name == "only in a card") {
				t.Errorf("left %+v, want a reason with %q", l, tt.want)
			}
			if got[0].Post.ID != "1" || got[0].Post.Title != "T1" {
				t.Errorf("post %+v", got[0].Post)
			}
		})
	}
}

func TestPlanEdits(t *testing.T) {
	missing, weak, other := use("a", "", content), use("a", "image", content), use("a", "photo", content)
	top := use("a", "", feature)
	draft := post("1", missing)
	draft.Status = "draft"
	page := post("1", missing)
	page.Kind = library.KindPage
	for _, tt := range []struct {
		name    string
		post    Post
		wishes  []library.ImageUse
		replace bool
		want    []Edit
		left    int
	}{
		{"a draft", draft, []library.ImageUse{missing}, false, []Edit{edit("a", "", "A")}, 0},
		{"a page", page, []library.ImageUse{missing}, false, []Edit{edit("a", "", "A")}, 0},
		{"used twice with the same alt text", post("1", missing, missing), []library.ImageUse{missing, missing}, false, []Edit{edit("a", "", "A")}, 0},
		{"in the text and in a card", card(post("1", missing), missing), []library.ImageUse{missing, missing}, false, []Edit{edit("a", "", "A")}, 0},
		{"a weak one, with replace", post("1", weak), []library.ImageUse{weak}, true, []Edit{edit("a", "image", "A")}, 0},
		{"two roles", post("1", top, missing), []library.ImageUse{top, missing}, false, []Edit{{"a", feature, "", "A"}, edit("a", "", "A")}, 0},
		// Undo could not tell these apart, so only the missing one is filled.
		{"missing and weak", post("1", weak, missing), []library.ImageUse{weak, missing}, true, []Edit{edit("a", "", "A")}, 1},
		{"two weak ones", post("1", weak, other), []library.ImageUse{weak, other}, true, []Edit{edit("a", "image", "A")}, 1},
		{"missing, and a weak one that stays", post("1", weak, missing), []library.ImageUse{weak, missing}, false, []Edit{edit("a", "", "A")}, 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var wishes []Wish
			for _, u := range tt.wishes {
				wishes = append(wishes, wish(tt.post, u, "A"))
			}
			s := newSite(tt.post)
			got, err := Plan(t.Context(), s, wishes, tt.replace)
			if err != nil || len(got) != 1 || !reflect.DeepEqual(got[0].Edits, tt.want) || len(got[0].Left) != tt.left {
				t.Errorf("got %+v, %v", got, err)
			}
			if len(s.reads) != 1 {
				t.Errorf("read %v", s.reads)
			}
		})
	}
}

func TestPlanKeepsTheOrderOfTheWishes(t *testing.T) {
	a, b := use("a", "", content), use("b", "", content)
	one, two := post("1", a, b), post("2", a)
	s := newSite(one, two)
	got, err := Plan(t.Context(), s, []Wish{wish(two, a, "A"), wish(one, a, "A"), wish(two, a, "Another"), wish(one, b, "B")}, false)
	if err != nil || len(got) != 2 || got[0].Post.ID != "2" || got[1].Post.ID != "1" {
		t.Fatalf("got %+v, %v", got, err)
	}
	if want := []Edit{edit("a", "", "A"), edit("b", "", "B")}; !reflect.DeepEqual(got[1].Edits, want) {
		t.Errorf("edits %+v", got[1].Edits)
	}
	if len(got[0].Left) != 1 || !strings.Contains(got[0].Left[0].Reason, "another text") {
		t.Errorf("left %+v", got[0].Left)
	}
	if !reflect.DeepEqual(s.reads, []string{"2", "1"}) {
		t.Errorf("read %v", s.reads)
	}
}

func TestPlanEndsAtAReadError(t *testing.T) {
	a := use("a", "", content)
	s := newSite(post("1", a))
	down := errors.New("no answer")
	s.readErr[1] = down
	got, err := Plan(t.Context(), s, []Wish{wish(post("1", a), a, "A")}, false)
	if !errors.Is(err, down) || got != nil {
		t.Errorf("got %+v, %v", got, err)
	}
}

func record(id int64, s State, edits ...Edit) Record {
	return Record{ID: id, Document: library.Document{ID: "1", Kind: library.KindPost, Title: "T1"}, Edits: edits, At: t0, State: s}
}

func undoing(r Record, id int64) Record {
	r.Undoes = id
	return r
}

func TestPlanUndoRefuses(t *testing.T) {
	e := edit("a", "", "A")
	for _, tt := range []struct {
		name string
		all  []Record
		want string
	}{
		{"an unknown record", []Record{record(2, Done, e)}, "there is no write 1"},
		{"a failed write", []Record{record(1, Failed, e)}, "failed"},
		{"taken back already", []Record{record(1, Done, e), undoing(record(2, Done, e), 1)}, "taken back by write 2"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s := newSite(post("1", use("a", "A", content)))
			_, err := PlanUndo(t.Context(), s, record(1, Done, e), tt.all)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("got %v, want %q", err, tt.want)
			}
		})
	}
}

func TestPlanUndo(t *testing.T) {
	e := edit("a", "", "A")
	written := use("a", "A", content)
	later := post("1", written, use("b", "typed since", content))
	later.UpdatedAt = t0.Add(time.Hour)
	back := []Edit{edit("a", "A", "")}
	for _, tt := range []struct {
		name string
		site []Post
		all  []Record
		want []Edit
		left string
	}{
		{"other edits stay", []Post{later}, []Record{record(1, Done, e)}, back, ""},
		{"a write of unknown outcome", []Post{later}, []Record{record(1, Started, e)}, back, ""},
		{"after an undo that failed", []Post{later}, []Record{record(1, Done, e), undoing(record(2, Failed, e), 1)}, back, ""},
		{"edited since", []Post{post("1", use("a", "Better", content))}, []Record{record(1, Done, e)}, nil, "no longer the one that was written"},
		{"gone", nil, []Record{record(1, Done, e)}, nil, "no longer on the site"},
		{"the old text is in use again", []Post{post("1", written, use("a", "", content))}, []Record{record(1, Done, e)}, nil, "could not be told apart"},
		{"two old texts for one new one", []Post{post("1", written, written)}, []Record{record(1, Done, e, edit("a", "image", "A"))}, nil, "cannot be put back exactly"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, err := PlanUndo(t.Context(), newSite(tt.site...), record(1, Done, e), tt.all)
			if err != nil || got.Undoes != 1 || got.Post.ID != "1" || !reflect.DeepEqual(got.Edits, tt.want) {
				t.Fatalf("got %+v, %v", got, err)
			}
			if tt.left == "" && len(got.Left) != 0 {
				t.Errorf("left %+v", got.Left)
			}
			for _, l := range got.Left {
				if !strings.Contains(l.Reason, tt.left) {
					t.Errorf("reason %q, want %q", l.Reason, tt.left)
				}
			}
			if tt.left != "" && len(got.Left) == 0 {
				t.Error("nothing left out")
			}
		})
	}
	s := newSite(later)
	s.readErr[1] = errors.New("no answer")
	if _, err := PlanUndo(t.Context(), s, record(1, Done, e), []Record{record(1, Done, e)}); err == nil {
		t.Error("planned without reading the post")
	}
}
