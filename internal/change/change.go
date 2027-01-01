// Package change plans changes to a site, makes them, and takes them back. Nothing else in
// ghost-images writes to a site.
package change

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/kevin-burns/ghost-images/internal/library"
)

// Edit gives a new alt text to every use of one image, in one role, that has the old one.
type Edit struct {
	Image string // as in library.ImageUse
	Role  library.Role
	Old   string
	New   string
}

// Post is a document as it is on the site now.
type Post struct {
	library.Document
	// Editable are the uses whose alt text a Writer may change. Document.Images can hold more: in
	// an HTML or Markdown card the alt text is part of the author's own text, so the owner must
	// allow it first. There is one entry for each use, also for equal ones, and URL, Role and Alt
	// are the same as there.
	Editable []library.ImageUse
	// InCards are the entries of Editable that are in HTML or Markdown cards.
	InCards []library.ImageUse
	// Cards is set if the owner allowed the alt texts in cards to change.
	Cards bool
	// Raw is what the site sent, and is kept before a change.
	Raw []byte
}

// Places counts the uses that an edit changes, and how many of them are in cards.
func (p Post) Places(e Edit) (all, inCards int) {
	return uses(p.Editable, e.Image, e.Role, e.Old), uses(p.InCards, e.Image, e.Role, e.Old)
}

// Reader reads a document just before it is planned or changed.
type Reader interface {
	// Read returns ErrGone if the site has no such document.
	Read(context.Context, library.Ref) (Post, error)
	// Check says why an edit that matches Post.Editable cannot be made, or returns nil. It sends
	// nothing.
	Check(Post, Edit) error
}

// Writer changes a site. It is a port of its own, so that a command that only reads is never
// given anything that can write.
type Writer interface {
	Reader
	// Write makes all the edits to a post that Read has just returned, in one request, and returns
	// the post as it is afterwards. It changes nothing else. It returns ErrConflict if the site
	// says that the post has changed since, and wraps ErrRefused whenever it is certain that
	// nothing was written.
	Write(context.Context, Post, []Edit) (Post, error)
}

var (
	ErrGone     = errors.New("it is no longer on the site")
	ErrConflict = errors.New("it was changed on the site at the same moment")
	// ErrRefused is wrapped by a Writer if it is certain that nothing was written.
	ErrRefused = errors.New("nothing was written")
)

// State says how far a write got.
type State string

const (
	// Started is recorded before the request. If it stays, the outcome is not known.
	Started State = "started"
	Done    State = "done"
	Failed  State = "failed"
)

// Record is one write to one document, kept with a copy of the document from before.
type Record struct {
	ID       int64
	Document library.Document // only its ID, kind, title, URL and status
	Edits    []Edit
	At       time.Time
	State    State
	// Undoes is the record that this one took back, or 0.
	Undoes int64
	// Cards is set if the write was allowed to change cards. Taking it back is allowed the same.
	Cards bool
	// Places is how many alt texts the edits change.
	Places int
}

// Undone says what later writes have taken back of a record.
type Undone struct {
	// By is the latest write that took some of it back and still holds.
	By int64
	// Partly is set if some of the record's edits are still in place.
	Partly bool
}

// TakenBack says, for each record that has been taken back at least in part, by which write.
func TakenBack(all []Record) map[int64]Undone {
	out := map[int64]Undone{}
	for _, r := range all {
		if left, by := inForce(all, r); by != 0 {
			out[r.ID] = Undone{By: by, Partly: len(left) > 0}
		}
	}
	return out
}

// inForce returns the edits of a record that have not been taken back, and the latest write that
// took back one of the others.
func inForce(all []Record, r Record) (left []Edit, by int64) {
	for _, e := range r.Edits {
		if n := takenBackBy(all, r.ID, e); n != 0 {
			by = max(by, n)
		} else {
			left = append(left, e)
		}
	}
	return left, by
}

// takenBackBy returns the later write that took back an edit of a record and still holds, or 0.
// It holds unless it was taken back itself.
func takenBackBy(all []Record, id int64, e Edit) int64 {
	var by int64
	back := e.reverse()
	for _, u := range all {
		if u.Undoes == id && u.ID > id && u.State == Done && slices.Contains(u.Edits, back) && takenBackBy(all, u.ID, back) == 0 {
			by = u.ID
		}
	}
	return by
}

// reverse is the edit that takes this one back.
func (e Edit) reverse() Edit { return Edit{Image: e.Image, Role: e.Role, Old: e.New, New: e.Old} }

// History keeps the records. A refresh never deletes from it.
type History interface {
	// Begin keeps a record, whose ID is ignored, with the copy, and returns its ID.
	Begin(ctx context.Context, r Record, copied []byte) (int64, error)
	// Finish records the outcome.
	Finish(ctx context.Context, id int64, s State) error
	// Records returns all records, oldest first.
	Records(context.Context) ([]Record, error)
	// Copy returns the copy kept with a record.
	Copy(ctx context.Context, id int64) ([]byte, error)
}
