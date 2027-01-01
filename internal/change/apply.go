package change

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/kevin-burns/ghost-images/internal/library"
)

// Run is everything a run that writes needs from the outside.
type Run struct {
	Writer  Writer
	History History
	Now     func() time.Time
	// Progress is called before each post, if it is set.
	Progress func(n, of int, p PostPlan)
}

// Written is a write and its record.
type Written struct {
	Record   int64
	Document library.Document
	Edits    []Edit
	// Post is the document as it was just before the write.
	Post Post
}

// Skipped is a post or page that a run did not change.
type Skipped struct {
	Document library.Document
	Edits    []Edit
	Reason   string
	// Post is the document as it was for the plan.
	Post Post
}

// Result says what Apply did.
type Result struct {
	Written []Written
	Left    []Skipped
	// Unknown are writes whose outcome could not be told. Their records stay started.
	Unknown []Written
	// NotReached are the plans that the run stopped before.
	NotReached []PostPlan
}

// timeout bounds each step that goes on although the run is cancelled.
const timeout = time.Minute

// Apply makes the edits of the plans, one post at a time. Plans without edits are passed over.
// It stops at the first write that goes wrong. A cancelled context stops it between posts only.
// The result is what was done, also if there is an error.
func (r Run) Apply(ctx context.Context, plans []PostPlan) (Result, error) {
	var res Result
	var todo []PostPlan
	for _, p := range plans {
		if len(p.Edits) > 0 {
			todo = append(todo, p)
		}
	}
	for n, p := range todo {
		if err := ctx.Err(); err != nil {
			res.NotReached = todo[n:]
			return res, err
		}
		if r.Progress != nil {
			r.Progress(n+1, len(todo), p)
		}
		reached, err := r.post(ctx, p, &res)
		if err != nil {
			if reached {
				n++
			}
			res.NotReached = todo[n:]
			return res, fmt.Errorf("%s %q: %w", p.Post.Kind, p.Post.Title, err)
		}
	}
	return res, nil
}

// post changes one document. reached says that it has a place in the result or in the history.
func (r Run) post(ctx context.Context, p PostPlan, res *Result) (reached bool, err error) {
	leave := func(reason string) {
		res.Left = append(res.Left, Skipped{Document: p.Post.Document, Edits: p.Edits, Reason: reason, Post: p.Post})
	}
	now, err := r.Writer.Read(ctx, p.Post.Ref())
	if errors.Is(err, ErrGone) {
		leave(fmt.Sprintf("the %s is no longer on the site", p.Post.Kind))
		return true, nil
	}
	if err != nil {
		return false, fmt.Errorf("read it before the write: %w", err)
	}
	if !now.UpdatedAt.Equal(p.Post.UpdatedAt) || !asPlanned(p.Post, now, p.Edits) {
		leave(fmt.Sprintf("the %s has changed since the plan was made", p.Post.Kind))
		return true, nil
	}
	doc := library.Document{ID: now.ID, Kind: now.Kind, Title: now.Title, URL: now.URL, Status: now.Status}
	places := 0
	for _, e := range p.Edits {
		all, _ := now.Places(e)
		places += all
	}
	id, err := r.History.Begin(ctx, Record{Document: doc, Edits: p.Edits, At: r.Now(), State: Started, Undoes: p.Undoes, Cards: p.Cards, Places: places}, now.Raw)
	if err != nil {
		return false, fmt.Errorf("keep the copy, so nothing was written: %w", err)
	}

	// From here the history has to learn what happened, so cancelling waits.
	written := Written{Record: id, Document: doc, Edits: p.Edits, Post: now}
	after, err := bounded(ctx, func(ctx context.Context) (Post, error) { return r.Writer.Write(ctx, now, p.Edits) })
	switch {
	case errors.Is(err, ErrConflict):
		leave(ErrConflict.Error())
		return true, r.finish(ctx, id, Failed)
	case err == nil && onlyTheEdits(now, after, p.Edits):
		res.Written = append(res.Written, written)
		return true, r.finish(ctx, id, Done)
	case err == nil:
		err = fmt.Errorf("after write %d the answer did not show just the new alt texts; the copy from before is kept", id)
	default:
		err = fmt.Errorf("write %d: %w", id, err)
	}

	// Something went wrong. The new texts on the site show that the write was made. Old ones do
	// not show the opposite, because the site may finish later: only a refusal does.
	again, readErr := bounded(ctx, func(ctx context.Context) (Post, error) { return r.Writer.Read(ctx, now.Ref()) })
	switch {
	case readErr == nil && inPlace(now, again, p.Edits):
		res.Written = append(res.Written, written)
		return true, errors.Join(err, r.finish(ctx, id, Done))
	case errors.Is(err, ErrRefused):
		leave("the write failed")
		return true, errors.Join(err, r.finish(ctx, id, Failed))
	}
	res.Unknown = append(res.Unknown, written)
	if readErr != nil {
		readErr = fmt.Errorf("the outcome is not known: %w", readErr)
	} else {
		readErr = errors.New("the outcome is not known")
	}
	return true, errors.Join(err, readErr)
}

func (r Run) finish(ctx context.Context, id int64, s State) error {
	_, err := bounded(ctx, func(ctx context.Context) (struct{}, error) { return struct{}{}, r.History.Finish(ctx, id, s) })
	if err != nil {
		return fmt.Errorf("record write %d as %s: %w", id, s, err)
	}
	return nil
}

// bounded runs a step that a cancelled run still has to finish.
func bounded[T any](ctx context.Context, step func(context.Context) (T, error)) (T, error) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), timeout)
	defer cancel()
	return step(ctx)
}

// asPlanned says that the uses the edits are about are as they were before.
func asPlanned(before, now Post, edits []Edit) bool {
	return !slices.ContainsFunc(edits, func(e Edit) bool {
		n := uses(now.Editable, e.Image, e.Role, e.Old)
		return n == 0 || n != uses(before.Editable, e.Image, e.Role, e.Old) ||
			uses(now.Editable, e.Image, e.Role, e.New) != uses(before.Editable, e.Image, e.Role, e.New)
	})
}

// inPlace says that every edit has been made.
func inPlace(before, now Post, edits []Edit) bool {
	return !slices.ContainsFunc(edits, func(e Edit) bool {
		return uses(now.Editable, e.Image, e.Role, e.Old) != 0 ||
			uses(now.Editable, e.Image, e.Role, e.New) < uses(before.Editable, e.Image, e.Role, e.Old)
	})
}

// onlyTheEdits says that each edit was made to every use it is for, and that no other image use
// changed.
func onlyTheEdits(before, after Post, edits []Edit) bool {
	if len(before.Images) != len(after.Images) {
		return false
	}
	made := map[Edit]int{}
	for i, was := range before.Images {
		is := after.Images[i]
		if is.URL != was.URL || is.Role != was.Role {
			return false
		}
		if is.Alt == was.Alt {
			continue
		}
		e := Edit{Image: was.URL, Role: was.Role, Old: was.Alt, New: is.Alt}
		if !slices.Contains(edits, e) {
			return false
		}
		made[e]++
	}
	return !slices.ContainsFunc(edits, func(e Edit) bool {
		return made[e] != uses(before.Editable, e.Image, e.Role, e.Old)
	})
}
