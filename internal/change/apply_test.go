package change

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kevin-burns/ghost-images/internal/library"
)

// world is a site that can be written to, and the history.
type world struct {
	*site
	records []Record
	copies  []string
	writes  []string

	beginErr, finishErr, writeErr error
	// lost makes a failing write do its work all the same.
	lost bool
	// spoil changes what the site keeps and answers.
	spoil func(*Post)
	// during is called while a write is under way.
	during func()
}

func newWorld(posts ...Post) *world { return &world{site: newSite(posts...)} }

func (w *world) Write(ctx context.Context, p Post, edits []Edit) (Post, error) {
	w.writes = append(w.writes, p.ID)
	if w.during != nil {
		w.during()
	}
	if ctx.Err() != nil {
		return Post{}, ctx.Err()
	}
	if _, bounded := ctx.Deadline(); !bounded {
		return Post{}, errors.New("no time limit")
	}
	if w.writeErr != nil && !w.lost {
		return Post{}, w.writeErr
	}
	now := w.posts[p.Ref()]
	now.UpdatedAt = now.UpdatedAt.Add(time.Minute)
	now.Images, now.Editable = slices.Clone(now.Images), slices.Clone(now.Editable)
	for _, all := range [][]library.ImageUse{now.Images[:len(now.Editable)], now.Editable} {
		for i, u := range all {
			for _, e := range edits {
				if u.URL == e.Image && u.Role == e.Role && u.Alt == e.Old {
					all[i].Alt = e.New
				}
			}
		}
	}
	if w.spoil != nil {
		w.spoil(&now)
	}
	w.posts[p.Ref()] = now
	if w.writeErr != nil {
		return Post{}, w.writeErr
	}
	return now, nil
}

func (w *world) Begin(_ context.Context, r Record, copied []byte) (int64, error) {
	if w.beginErr != nil {
		return 0, w.beginErr
	}
	r.ID = int64(len(w.records) + 1)
	w.records = append(w.records, r)
	w.copies = append(w.copies, string(copied))
	return r.ID, nil
}

func (w *world) Finish(ctx context.Context, id int64, s State) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if w.finishErr != nil {
		return w.finishErr
	}
	w.records[id-1].State = s
	return nil
}

func (w *world) Records(context.Context) ([]Record, error) { return slices.Clone(w.records), nil }

func (w *world) Copy(_ context.Context, id int64) ([]byte, error) { return []byte(w.copies[id-1]), nil }

func (w *world) run() Run {
	return Run{Writer: w, History: w, Now: func() time.Time { return t0 }}
}

var missing = use("a", "", content)

// twoPosts are a world with two posts to change and the plan for them.
func twoPosts(t *testing.T) (*world, []PostPlan) {
	t.Helper()
	one, two := post("1", missing, use("b", "B", content)), post("2", missing)
	w := newWorld(one, two)
	plans, err := Plan(t.Context(), w, []Wish{wish(one, missing, "A"), wish(two, missing, "A")}, false)
	if err != nil {
		t.Fatal(err)
	}
	w.reads = nil
	return w, plans
}

func ids(written []Written) []string {
	var out []string
	for _, x := range written {
		out = append(out, x.Document.ID)
	}
	return out
}

func states(records []Record) []State {
	var out []State
	for _, r := range records {
		out = append(out, r.State)
	}
	return out
}

func TestApply(t *testing.T) {
	a, b := use("a", "", content), use("b", "", feature)
	draft := card(post("1", a, b, a), a) // a card with the same image keeps its alt text
	draft.Status = "draft"
	page := post("2", a)
	page.Kind = library.KindPage
	w := newWorld(draft, page)
	plans, err := Plan(t.Context(), w, []Wish{wish(draft, a, "A"), wish(draft, b, "B"), wish(page, a, "A")}, false)
	if err != nil {
		t.Fatal(err)
	}
	var seen []int
	run := w.run()
	run.Progress = func(n, of int, _ PostPlan) { seen = append(seen, n, of) }
	res, err := run.Apply(t.Context(), append([]PostPlan{{Post: post("3")}}, plans...))
	if err != nil || len(res.Left)+len(res.Unknown)+len(res.NotReached) != 0 {
		t.Fatalf("got %+v, %v", res, err)
	}
	if !reflect.DeepEqual(w.writes, []string{"1", "2"}) || !reflect.DeepEqual(seen, []int{1, 2, 2, 2}) {
		t.Errorf("writes %v, progress %v", w.writes, seen)
	}
	want := Record{
		ID:       1,
		Document: library.Document{ID: "1", Kind: library.KindPost, Title: "T1", URL: "u1", Status: "draft"},
		Edits:    []Edit{edit("a", "", "A"), {"b", feature, "", "B"}},
		At:       t0, State: Done, Places: 3,
	}
	if !reflect.DeepEqual(w.records[0], want) || w.copies[0] != "raw 1" || w.records[1].Document.Kind != library.KindPage {
		t.Errorf("records %+v, copies %v", w.records, w.copies)
	}
	if res.Written[0].Record != 1 || !reflect.DeepEqual(res.Written[0].Edits, want.Edits) {
		t.Errorf("written %+v", res.Written)
	}
}

func TestApplyLeavesOut(t *testing.T) {
	for _, tt := range []struct {
		name   string
		change func(*world)
		want   string
		states []State
	}{
		{"gone", func(w *world) { delete(w.posts, ref("1")) }, "no longer on the site", []State{Done}},
		{"changed", func(w *world) {
			p := w.posts[ref("1")]
			p.UpdatedAt = t0.Add(time.Second)
			w.posts[ref("1")] = p
		}, "changed since the plan", []State{Done}},
		{"another alt text", func(w *world) { w.posts[ref("1")] = post("1", use("a", "typed", content)) }, "changed since the plan", []State{Done}},
		{"changed at the same moment", func(w *world) {
			w.writeErr = ErrConflict
			w.during = func() {
				if len(w.writes) > 1 {
					w.writeErr = nil
				}
			}
		}, ErrConflict.Error(), []State{Failed, Done}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			w, plans := twoPosts(t)
			tt.change(w)
			res, err := w.run().Apply(t.Context(), plans)
			if err != nil || !reflect.DeepEqual(ids(res.Written), []string{"2"}) || len(res.Left) != 1 || len(res.NotReached) != 0 {
				t.Fatalf("got %+v, %v", res, err)
			}
			if l := res.Left[0]; l.Document.ID != "1" || !strings.Contains(l.Reason, tt.want) || len(l.Edits) != 1 {
				t.Errorf("left %+v", l)
			}
			if !reflect.DeepEqual(states(w.records), tt.states) {
				t.Errorf("records %v, want %v", states(w.records), tt.states)
			}
		})
	}
}

// Each of these ends the run at the first post.
func TestApplyStops(t *testing.T) {
	down := errors.New("no answer")
	refused := fmt.Errorf("%w: %w", ErrRefused, down)
	for _, tt := range []struct {
		name    string
		change  func(*world)
		states  []State
		written []string
		left    int
		unknown int
		next    []string // posts not reached
		want    string
	}{
		{"the first read fails", func(w *world) { w.readErr[1] = down }, nil, nil, 0, 0, []string{"1", "2"}, "no answer"},
		{"the copy cannot be kept", func(w *world) { w.beginErr = down }, nil, nil, 0, 0, []string{"1", "2"}, "nothing was written"},
		{"the write is refused", func(w *world) { w.writeErr = refused }, []State{Failed}, nil, 1, 0, []string{"2"}, "no answer"},
		{"refused, and the post cannot be read", func(w *world) { w.writeErr, w.readErr[2] = refused, down }, []State{Failed}, nil, 1, 0, []string{"2"}, "no answer"},
		// Ghost may finish later, so the old text does not prove that nothing was written.
		{"the write fails", func(w *world) { w.writeErr = down }, []State{Started}, nil, 0, 1, []string{"2"}, "no answer\nthe outcome is not known"},
		{"the write is made and the answer lost", func(w *world) { w.writeErr, w.lost = down, true }, []State{Done}, []string{"1"}, 0, 0, []string{"2"}, "no answer"},
		{"the outcome cannot be read", func(w *world) { w.writeErr, w.readErr[2] = down, down }, []State{Started}, nil, 0, 1, []string{"2"}, "not known"},
		{"the outcome cannot be told", func(w *world) {
			w.writeErr, w.lost = down, true
			w.spoil = func(p *Post) { *p = post("1", use("a", "something else", content)) }
		}, []State{Started}, nil, 0, 1, []string{"2"}, "not known"},
		{"the outcome cannot be recorded", func(w *world) { w.finishErr = down }, []State{Started}, []string{"1"}, 0, 0, []string{"2"}, "record write 1 as done"},
		{"a failure cannot be recorded", func(w *world) { w.writeErr, w.finishErr = refused, down }, []State{Started}, nil, 1, 0, []string{"2"}, "record write 1 as failed"},
		{"another image changed", func(w *world) {
			w.spoil = func(p *Post) { p.Images[1].Alt = "gone wrong" }
		}, []State{Done}, []string{"1"}, 0, 0, []string{"2"}, "did not show just the new alt texts"},
		{"an image went missing", func(w *world) {
			w.spoil = func(p *Post) { p.Images = p.Images[:1] }
		}, []State{Done}, []string{"1"}, 0, 0, []string{"2"}, "did not show just"},
		{"the answer is without the new text", func(w *world) {
			w.spoil = func(p *Post) { p.Images[0].Alt, p.Editable[0].Alt = "", "" }
		}, []State{Started}, nil, 0, 1, []string{"2"}, "did not show just"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			w, plans := twoPosts(t)
			tt.change(w)
			res, err := w.run().Apply(t.Context(), plans)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error %v, want %q", err, tt.want)
			}
			if !reflect.DeepEqual(states(w.records), tt.states) {
				t.Errorf("records %v, want %v", states(w.records), tt.states)
			}
			var next []string
			for _, p := range res.NotReached {
				next = append(next, p.Post.ID)
			}
			if !reflect.DeepEqual(ids(res.Written), tt.written) || len(res.Left) != tt.left || len(res.Unknown) != tt.unknown || !reflect.DeepEqual(next, tt.next) {
				t.Errorf("result %+v", res)
			}
			if w.beginErr != nil && len(w.writes) != 0 {
				t.Error("wrote without a copy")
			}
		})
	}
}

func TestCancellingWaitsForThePostUnderWay(t *testing.T) {
	w, plans := twoPosts(t)
	ctx, cancel := context.WithCancel(t.Context())
	w.during = cancel
	res, err := w.run().Apply(ctx, plans)
	if !errors.Is(err, context.Canceled) || !reflect.DeepEqual(ids(res.Written), []string{"1"}) || len(res.NotReached) != 1 {
		t.Errorf("got %+v, %v", res, err)
	}
	if !reflect.DeepEqual(states(w.records), []State{Done}) || len(w.writes) != 1 {
		t.Errorf("records %v, writes %v", states(w.records), w.writes)
	}
}

func TestUndoAndUndoAgain(t *testing.T) {
	w, plans := twoPosts(t)
	if _, err := w.run().Apply(t.Context(), plans[:1]); err != nil {
		t.Fatal(err)
	}
	undo := func(id int64) {
		t.Helper()
		p, err := PlanUndo(t.Context(), w, w.records[id-1], w.records)
		if err != nil {
			t.Fatal(err)
		}
		if res, err := w.run().Apply(t.Context(), []PostPlan{p}); err != nil || len(res.Written) != 1 {
			t.Fatalf("got %+v, %v", res, err)
		}
	}
	alt := func() string { return w.posts[ref("1")].Images[0].Alt }

	undo(1)
	if alt() != "" || w.records[1].Undoes != 1 || w.records[1].State != Done {
		t.Errorf("alt %q, record %+v", alt(), w.records[1])
	}
	if _, err := PlanUndo(t.Context(), w, w.records[0], w.records); err == nil {
		t.Error("took the same write back twice")
	}
	undo(2)
	if alt() != "A" || w.records[2].Undoes != 2 {
		t.Errorf("alt %q, record %+v", alt(), w.records[2])
	}
}

func TestApplyRecordsWhetherCardsWereAllowed(t *testing.T) {
	for _, cards := range []bool{false, true} {
		one := post("1", missing)
		one.Cards = cards
		w := newWorld(one)
		plans, err := Plan(t.Context(), w, []Wish{wish(one, missing, "A")}, false)
		if err != nil {
			t.Fatal(err)
		}
		res, err := w.run().Apply(t.Context(), plans)
		if err != nil || w.records[0].Cards != cards || !reflect.DeepEqual(res.Written[0].Post.Editable, one.Editable) {
			t.Fatalf("cards %v: %+v %+v, %v", cards, res, w.records, err)
		}
		// The record of the undo keeps what the write was allowed, whatever the reader was.
		p, err := PlanUndo(t.Context(), w, w.records[0], w.records)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.run().Apply(t.Context(), []PostPlan{p}); err != nil || w.records[1].Cards != cards {
			t.Errorf("cards %v: undo %+v, %v", cards, w.records[1], err)
		}
	}
}
