package suggest

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/kevin-burns/ghost-images/internal/library"
)

type decisions struct {
	Store
	all     []Suggestion
	err     error
	decided [][]Suggestion
}

func (d *decisions) Suggestions(context.Context) ([]Suggestion, error) { return d.all, d.err }

func (d *decisions) Decide(_ context.Context, s []Suggestion) error {
	d.decided = append(d.decided, s)
	return nil
}

func TestReopen(t *testing.T) {
	place := func(image string) Place {
		return Place{library.Ref{Kind: library.KindPost, ID: "1"}, image, library.RoleContent}
	}
	d := &decisions{all: []Suggestion{
		{ID: 1, Place: place("a"), Text: "A", State: Accepted},
		{ID: 2, Place: place("b"), State: Rejected},
		{ID: 3, Place: place("c"), State: Accepted},
	}}
	if err := Reopen(t.Context(), d, []Place{place("a"), place("b"), place("unknown")}); err != nil {
		t.Fatal(err)
	}
	if want := [][]Suggestion{{{ID: 1, Place: place("a"), Text: "A", State: Open}}}; !reflect.DeepEqual(d.decided, want) {
		t.Errorf("got %+v", d.decided)
	}
	d.decided = nil
	if err := Reopen(t.Context(), d, []Place{place("b")}); err != nil || d.decided != nil {
		t.Errorf("got %+v, %v", d.decided, err)
	}
	d.err = errors.New("no store")
	if err := Reopen(t.Context(), d, []Place{place("a")}); !errors.Is(err, d.err) {
		t.Errorf("got %v", err)
	}
}
