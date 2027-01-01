package index

import (
	"database/sql"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/kevin-burns/ghost-images/internal/change"
	"github.com/kevin-burns/ghost-images/internal/library"
	"github.com/kevin-burns/ghost-images/internal/suggest"
)

func record(id int64) change.Record {
	return change.Record{
		ID:       id,
		Document: library.Document{ID: "1", Kind: library.KindPage, Title: "T", URL: "u", Status: "draft"},
		Edits: []change.Edit{
			{Image: "b", Role: library.RoleFeature, Old: "", New: "B"},
			{Image: "a", Role: library.RoleContent, Old: "image", New: "A"},
		},
		At:    t0,
		State: change.Started,
	}
}

func TestHistorySurvivesARefreshAndClosing(t *testing.T) {
	path := filepath.Join(t.TempDir(), "i.db")
	x := open(t, path)
	d := doc("1", use("a", "", library.RoleContent))
	d.Kind = library.KindPage
	apply(t, x, library.Update{Put: []library.Document{d}})
	if got, err := x.Records(t.Context()); err != nil || len(got) != 0 {
		t.Fatalf("got %+v, %v", got, err)
	}
	one, two := record(1), record(2)
	two.Undoes, two.Cards, two.Places = 1, true, 3
	// The ID given is ignored. The copy is kept byte for byte.
	copied := []byte("{\"x\":\"\x00\xff\"}\n")
	for i, r := range []change.Record{one, two} {
		r.ID = 99
		id, err := x.Begin(t.Context(), r, copied)
		if err != nil || id != int64(i+1) {
			t.Fatalf("got %d, %v", id, err)
		}
	}
	if err := x.Finish(t.Context(), 1, change.Done); err != nil {
		t.Fatal(err)
	}
	if err := x.Finish(t.Context(), 9, change.Done); err == nil {
		t.Error("finished a write that does not exist")
	}
	if err := x.Finish(t.Context(), 2, "neither"); err == nil {
		t.Error("kept an unknown state")
	}
	if _, err := x.Begin(t.Context(), record(3), nil); err == nil {
		t.Error("recorded a write without a copy")
	}

	apply(t, x, library.Update{Remove: []library.Ref{d.Ref()}})
	if err := x.Close(); err != nil {
		t.Fatal(err)
	}
	x = open(t, path)
	one.State = change.Done
	got, err := x.Records(t.Context())
	if want := []change.Record{one, two}; err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, %v\nwant %+v", got, err, want)
	}
	kept, err := x.Copy(t.Context(), 1)
	if err != nil || !reflect.DeepEqual(kept, copied) {
		t.Errorf("copy %q, %v", kept, err)
	}
	if _, err := x.Copy(t.Context(), 9); err == nil {
		t.Error("got a copy of a write that does not exist")
	}
}

// Version 5 had suggestions but no history. Opening such a file keeps them.
func TestVersion5IsUpgraded(t *testing.T) {
	path := filepath.Join(t.TempDir(), "i.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range migrations[:5] {
		if _, err := db.ExecContext(t.Context(), m); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.ExecContext(t.Context(), `PRAGMA user_version = 5;
		INSERT INTO images (id, url) VALUES (1, 'a');
		INSERT INTO suggestions VALUES (1, 'post', '1', 1, 'content', 'A', 'm', '2026-10-12T08:30:00.123Z', 'accepted')`); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	x := open(t, path)
	got, err := x.Suggestions(t.Context())
	want := []suggest.Suggestion{{ID: 1, Place: suggest.Place{Document: library.Ref{Kind: library.KindPost, ID: "1"}, Image: "a", Role: library.RoleContent}, Text: "A", By: "m", At: t0, State: suggest.Accepted}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, %v", got, err)
	}
	if _, err := x.Begin(t.Context(), record(0), []byte("c")); err != nil {
		t.Error(err)
	}
}
