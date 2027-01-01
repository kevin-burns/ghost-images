package index

import (
	"path/filepath"
	"reflect"
	"testing"

	"github.com/kevin-burns/ghost-images/internal/library"
	"github.com/kevin-burns/ghost-images/internal/suggest"
)

func TestSuggestionsSurviveARefresh(t *testing.T) {
	path := filepath.Join(t.TempDir(), "i.db")
	x := open(t, path)
	d := doc("1", use("a", "", library.RoleContent), use("b", "", library.RoleContent))
	apply(t, x, library.Update{Put: []library.Document{d}})
	a := suggest.Suggestion{ID: 1, Place: suggest.Place{Document: d.Ref(), Image: "a", Role: library.RoleContent}, Text: "A", By: "m", At: t0, State: suggest.Open}
	b := a
	b.ID, b.Image, b.Text = 2, "b", "B"
	for _, s := range []suggest.Suggestion{a, b} {
		if err := x.Suggest(t.Context(), s); err != nil {
			t.Fatal(err)
		}
	}
	second := a
	second.Text = "From a run at the same time"
	if err := x.Suggest(t.Context(), second); err != nil {
		t.Error(err)
	}
	unknown := a
	unknown.Image = "unknown"
	if err := x.Suggest(t.Context(), unknown); err == nil {
		t.Error("kept a suggestion for an unknown image")
	}

	b.Text, b.By, b.State = "Better", "owner", suggest.Accepted
	if err := x.Decide(t.Context(), []suggest.Suggestion{b}); err != nil {
		t.Fatal(err)
	}
	rejected := a
	rejected.State = suggest.Rejected
	if err := x.Decide(t.Context(), []suggest.Suggestion{rejected, {ID: 9, State: suggest.Open}}); err == nil {
		t.Error("decided about a suggestion that does not exist")
	}
	if err := x.SetSetting(t.Context(), "model", "old"); err != nil {
		t.Fatal(err)
	}
	if err := x.SetSetting(t.Context(), "model", "new"); err != nil {
		t.Fatal(err)
	}

	apply(t, x, library.Update{Put: []library.Document{d}}) // as a full refresh does
	if err := x.Close(); err != nil {
		t.Fatal(err)
	}
	x = open(t, path)
	got, err := x.Suggestions(t.Context())
	if want := []suggest.Suggestion{a, b}; err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, %v\nwant %+v", got, err, want)
	}
	model, err := x.Setting(t.Context(), "model")
	none, err2 := x.Setting(t.Context(), "none")
	if model != "new" || none != "" || err != nil || err2 != nil {
		t.Errorf("settings: %q %v, %q %v", model, err, none, err2)
	}
}
