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
	// unusable says why an edit with this new text cannot be made.
	unusable map[string]error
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

func (s *site) Check(_ Post, e Edit) error { return s.unusable[e.New] }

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
		{"in the text and in a card", card(post("1", missing), missing), []library.ImageUse{missing, missing}, false, []Edit{edit("a", "", "A")}, 1},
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
		{"taken back already", []Record{record(1, Done, e), undoing(record(2, Done, edit("a", "A", "")), 1)}, "taken back by write 2"},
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

// inCards is a post where the owner allowed cards, with one use of the image in a card.
func inCards(id string, block, card library.ImageUse) Post {
	p := post(id, block, card)
	p.InCards, p.Cards = []library.ImageUse{card}, true
	return p
}

func TestPlanWarnsAboutCardUsesBesideOthers(t *testing.T) {
	a := use("a", "", content)
	for _, tt := range []struct {
		name  string
		cards bool
		want  string
	}{
		{"without permission", false, "part of your own text"},
		{"with permission", true, "cannot be told apart safely"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			p := card(post("1", a), a)
			p.Cards = tt.cards
			got, err := Plan(t.Context(), newSite(p), []Wish{wish(p, a, "A"), wish(p, a, "A")}, false)
			if err != nil || len(got[0].Edits) != 1 || len(got[0].Left) != 1 {
				t.Fatalf("got %+v, %v", got, err)
			}
			if l := got[0].Left[0]; !l.InCard || !strings.Contains(l.Reason, tt.want) {
				t.Errorf("left %+v, want %q", l, tt.want)
			}
			// The same reason when no use can be changed.
			only := card(post("1"), a)
			only.Cards = tt.cards
			alone, err := Plan(t.Context(), newSite(only), []Wish{wish(only, a, "A")}, false)
			if err != nil || len(alone[0].Left) != 1 || alone[0].Left[0] != got[0].Left[0] {
				t.Errorf("got %+v, %v", alone, err)
			}
		})
	}
}

func TestPlanLeavesOutWhatCannotBeWritten(t *testing.T) {
	a, b := use("a", "", content), use("b", "", content)
	s := newSite(post("1", a, b))
	s.unusable = map[string]error{"*A*": errors.New("formatting")}
	got, err := Plan(t.Context(), s, []Wish{wish(post("1"), a, "*A*"), wish(post("1"), b, "B")}, false)
	if err != nil || !reflect.DeepEqual(got[0].Edits, []Edit{edit("b", "", "B")}) || len(got[0].Left) != 1 || got[0].Left[0].Reason != "formatting" {
		t.Errorf("got %+v, %v", got, err)
	}

	s = newSite(post("1", use("a", "A", content), use("b", "B", content)))
	s.unusable = map[string]error{"*was*": errors.New("formatting")}
	e := edit("a", "*was*", "A")
	rec := record(1, Done, e, edit("b", "", "B"))
	back, err := PlanUndo(t.Context(), s, rec, []Record{rec})
	if err != nil || !reflect.DeepEqual(back.Edits, []Edit{edit("b", "B", "")}) || len(back.Left) != 1 || back.Left[0].Reason != "formatting" {
		t.Errorf("undo: got %+v, %v", back, err)
	}
}

func TestPlaces(t *testing.T) {
	a := use("a", "", content)
	p := inCards("1", a, a)
	p.Editable = append(p.Editable, use("a", "other", content), use("a", "", feature))
	if all, cards := p.Places(edit("a", "", "A")); all != 2 || cards != 1 {
		t.Errorf("got %d, %d", all, cards)
	}
}

// A record is taken back edit by edit, and a take-back that was itself taken back does not count.
func TestTakenBack(t *testing.T) {
	a, b := edit("a", "", "A"), edit("b", "", "B")
	backA, backB := edit("a", "A", ""), edit("b", "B", "")
	one := record(1, Done, a, b)
	for _, tt := range []struct {
		name  string
		later []Record
		want  map[int64]Undone
		offer []Edit
	}{
		{"nothing", nil, map[int64]Undone{}, []Edit{backA, backB}},
		{"all", []Record{undoing(record(2, Done, backA, backB), 1)}, map[int64]Undone{1: {By: 2}}, nil},
		{"part", []Record{undoing(record(2, Done, backA), 1)}, map[int64]Undone{1: {By: 2, Partly: true}}, []Edit{backB}},
		{"in two parts", []Record{undoing(record(2, Done, backA), 1), undoing(record(3, Done, backB), 1)}, map[int64]Undone{1: {By: 3}}, nil},
		{"undone again", []Record{undoing(record(2, Done, backA, backB), 1), undoing(record(3, Done, a, b), 2)},
			map[int64]Undone{2: {By: 3}}, []Edit{backA, backB}},
		{"partly undone again", []Record{undoing(record(2, Done, backA, backB), 1), undoing(record(3, Done, b), 2)},
			map[int64]Undone{1: {By: 2, Partly: true}, 2: {By: 3, Partly: true}}, []Edit{backB}},
		{"and once more", []Record{undoing(record(2, Done, backA, backB), 1), undoing(record(3, Done, a, b), 2), undoing(record(4, Done, backA, backB), 3)},
			map[int64]Undone{1: {By: 2}, 3: {By: 4}}, nil},
		{"an undo that failed", []Record{undoing(record(2, Failed, backA, backB), 1)}, map[int64]Undone{}, []Edit{backA, backB}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			all := append([]Record{one}, tt.later...)
			if got := TakenBack(all); !reflect.DeepEqual(got, tt.want) && len(got)+len(tt.want) != 0 {
				t.Errorf("taken back %+v, want %+v", got, tt.want)
			}
			// The site holds what the record wrote, and the other use too.
			s := newSite(post("1", use("a", "A", content), use("b", "B", content)))
			got, err := PlanUndo(t.Context(), s, one, all)
			if tt.offer == nil {
				if err == nil || !strings.Contains(err.Error(), "already taken back") {
					t.Errorf("got %+v, %v", got, err)
				}
				return
			}
			if err != nil || !reflect.DeepEqual(got.Edits, tt.offer) || len(got.Left) != 0 {
				t.Errorf("got %+v, %v; want %+v", got, err, tt.offer)
			}
		})
	}
}
