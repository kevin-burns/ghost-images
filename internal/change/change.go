// Package change plans changes to a site, makes them, and takes them back. Nothing else in
// ghost-images writes to a site.
package change

import (
	"context"
	"errors"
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
	// Raw is what the site sent, and is kept before a change.
	Raw []byte
}

// Reader reads a document just before it is planned or changed.
type Reader interface {
	// Read returns ErrGone if the site has no such document.
	Read(context.Context, library.Ref) (Post, error)
}

// Writer changes a site. It is a port of its own, so that a command that only reads is never
// given anything that can write.
type Writer interface {
	Reader
	// Write makes all the edits to a post that Read has just returned, in one request, and returns
	// the post as it is afterwards. It changes nothing else. It returns ErrConflict if the site
	// says that the post has changed since.
	Write(context.Context, Post, []Edit) (Post, error)
}

var (
	ErrGone     = errors.New("it is no longer on the site")
	ErrConflict = errors.New("it was changed on the site at the same moment")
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
}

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
