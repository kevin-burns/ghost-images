package library

import (
	"context"
	"errors"
	"fmt"
	"iter"
	"time"
)

// Ref identifies a document on its site.
type Ref struct {
	Kind Kind
	ID   string
}

// Ref returns the document's identity.
func (d Document) Ref() Ref { return Ref{Kind: d.Kind, ID: d.ID} }

// Stamp is a document's identity and when it last changed.
type Stamp struct {
	Ref
	UpdatedAt time.Time
}

// Source is a site that documents are read from. It cannot write.
type Source interface {
	// Site is the site's address.
	Site() string
	// SeesEverything reports whether List includes all content and Documents all of its images.
	SeesEverything() bool
	// List returns a stamp for every document the source can see.
	List(context.Context) ([]Stamp, error)
	// Documents reads the given documents, in any order. It stops at the first error.
	Documents(context.Context, []Ref) iter.Seq2[Document, error]
}

// Index keeps what was read from one site.
type Index interface {
	State(context.Context) (State, error)
	// Apply makes the whole update or none of it. Images that are no longer used stay known.
	Apply(context.Context, Update) error
}

// State is what an index holds, as far as a refresh needs to know. Before the first refresh
// it is the zero value.
type State struct {
	Site           string
	SeesEverything bool
	RefreshedAt    time.Time
	Documents      map[Ref]time.Time
}

// Update is the outcome of one refresh.
type Update struct {
	Site           string
	SeesEverything bool
	At             time.Time
	Put            []Document
	Remove         []Ref
}

// Result counts what a refresh did.
type Result struct {
	Added, Updated, Removed, Unchanged int
}

// Refresh brings the index up to date with the site. It reads only documents whose time of
// change differs from the index, unless full is set or the index was made with a key that sees
// more or less. If anything cannot be read the index is left as it was.
func Refresh(ctx context.Context, src Source, idx Index, full bool, now time.Time) (Result, error) {
	var res Result
	old, err := idx.State(ctx)
	if err != nil {
		return res, err
	}
	first := old.RefreshedAt.IsZero()
	if !first && old.Site != src.Site() {
		return res, fmt.Errorf("this index is for %s, not %s", old.Site, src.Site())
	}
	full = full || old.SeesEverything != src.SeesEverything()

	stamps, err := src.List(ctx)
	if err != nil {
		return res, err
	}
	up := Update{Site: src.Site(), SeesEverything: src.SeesEverything(), At: now}
	var fetch []Ref
	listed := make(map[Ref]bool, len(stamps))
	for _, s := range stamps {
		listed[s.Ref] = true
		at, known := old.Documents[s.Ref]
		switch {
		case !known:
			res.Added++
		case full || !at.Equal(s.UpdatedAt):
			res.Updated++
		default:
			res.Unchanged++
			continue
		}
		fetch = append(fetch, s.Ref)
	}
	for ref := range old.Documents {
		if !listed[ref] {
			up.Remove = append(up.Remove, ref)
		}
	}
	res.Removed = len(up.Remove)

	for d, err := range src.Documents(ctx, fetch) {
		if err != nil {
			return Result{}, err
		}
		up.Put = append(up.Put, d)
	}
	if len(up.Put) != len(fetch) {
		return Result{}, errors.New("the site changed during the refresh; try again")
	}
	if err := idx.Apply(ctx, up); err != nil {
		return Result{}, err
	}
	return res, nil
}

// Coverage says how much of the site an index knows.
type Coverage struct {
	RefreshedAt    time.Time
	SeesEverything bool
	Documents      int
	Unread         int
}

// ProvesUnused reports whether an image with no uses in the index is really unused. Anything
// short of a complete read leaves room for a use that was not seen.
func (c Coverage) ProvesUnused() bool {
	return !c.RefreshedAt.IsZero() && c.SeesEverything && c.Unread == 0
}

// Image is an image the index knows and how often it is used.
type Image struct {
	URL  string
	Uses int
}

// Placement is one use of an image and the document it is in. Document.Images is not filled.
type Placement struct {
	Document Document
	Use      ImageUse
}
