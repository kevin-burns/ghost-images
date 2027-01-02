// Package writing is what the commands and the web app share when they write alt texts: which
// texts are accepted, how a write is taken back, and what follows a run. The changes themselves
// are made by package change.
package writing

import (
	"context"
	"slices"
	"time"

	"github.com/kevin-burns/altsheet/internal/audit"
	"github.com/kevin-burns/altsheet/internal/change"
	"github.com/kevin-burns/altsheet/internal/library"
	"github.com/kevin-burns/altsheet/internal/suggest"
)

// Accepted is an index that knows the uses of the images and what was decided about them.
type Accepted interface {
	audit.Index
	suggest.Store
}

// Wishes are the accepted texts for every use that the audit reports in their place. A place can
// hold several uses.
func Wishes(ctx context.Context, idx Accepted) ([]change.Wish, error) {
	report, err := audit.AltTextIn(ctx, idx)
	if err != nil {
		return nil, err
	}
	items, err := suggest.List(ctx, idx, report.Findings)
	if err != nil {
		return nil, err
	}
	accepted := map[suggest.Place]string{}
	for _, i := range items {
		if i.State == suggest.Accepted {
			accepted[i.Place] = i.Text
		}
	}
	var out []change.Wish
	for _, f := range report.Findings {
		if text, ok := accepted[suggest.PlaceOf(f.Placement)]; ok {
			out = append(out, change.Wish{Placement: f.Placement, Text: text})
		}
	}
	return out, nil
}

// PlanUndo says how to take back the write with the number id. It asks open for a reader that may
// change cards exactly if that write could, and returns it with the plan.
func PlanUndo[R change.Reader](ctx context.Context, h change.History, open func(cards bool) (R, error), id int64) (change.PostPlan, R, error) {
	var none R
	records, err := h.Records(ctx)
	if err != nil {
		return change.PostPlan{}, none, err
	}
	rec, _ := find(records, id)
	reader, err := open(rec.Cards)
	if err != nil {
		return change.PostPlan{}, none, err
	}
	p, err := change.PlanUndo(ctx, reader, change.Record{ID: id}, records)
	return p, reader, err
}

func find(records []change.Record, id int64) (change.Record, bool) {
	if i := slices.IndexFunc(records, func(r change.Record) bool { return r.ID == id }); i >= 0 {
		return records[i], true
	}
	return change.Record{}, false
}

// Reopen makes the suggestions of a write open again after the write with the number undone was
// taken back. Taking back an undo brings the accepted texts back, so then there is nothing to
// review. It goes on if ctx is cancelled, because the site has changed already.
func Reopen(ctx context.Context, idx interface {
	change.History
	suggest.Store
}, undone int64, res change.Result) error {
	touched := Touched(res)
	if len(touched) == 0 {
		return nil
	}
	ctx = context.WithoutCancel(ctx)
	records, err := idx.Records(ctx)
	if err != nil {
		return err
	}
	if rec, ok := find(records, undone); ok && rec.Undoes != 0 {
		return nil
	}
	var back []suggest.Place
	for _, w := range touched {
		for _, e := range w.Edits {
			back = append(back, suggest.Place{Document: w.Document.Ref(), Image: e.Image, Role: e.Role})
		}
	}
	return suggest.Reopen(ctx, idx, back)
}

// Touched are the writes after which a post can be different. Those with an unknown outcome
// count: the text may have changed on the site.
func Touched(res change.Result) []change.Written { return slices.Concat(res.Written, res.Unknown) }

// Refresh brings the index up to date after a run. It does nothing if no post was touched.
func Refresh(ctx context.Context, src library.Source, idx library.Index, now time.Time, res change.Result) error {
	var refs []library.Ref
	for _, w := range Touched(res) {
		refs = append(refs, w.Document.Ref())
	}
	if len(refs) == 0 {
		return nil
	}
	_, err := library.Refresh(ctx, src, idx, false, now, refs...)
	return err
}
