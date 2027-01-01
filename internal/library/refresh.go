package library

import (
	"context"
	"errors"
	"fmt"
	"iter"
	"slices"
	"sync"
	"time"
)

// Ref identifies a document on its site.
type Ref struct {
	Kind Kind
	ID   string
}

// Ref returns the document's identity.
func (d Document) Ref() Ref { return Ref{Kind: d.Kind, ID: d.ID} }

// Stamp is a document's identity and when it last changed. The time is zero if the site does not
// say, and then every refresh reads the document.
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
	// Original returns the address of the file as it was uploaded, which is imageURL itself if
	// the site keeps no other. An error means it could not find out. It must be safe for
	// concurrent use.
	Original(ctx context.Context, imageURL string) (string, error)
}

// Index keeps what was read from one site.
type Index interface {
	State(context.Context) (State, error)
	// Apply makes the whole update or none of it. Images that are no longer used stay known.
	Apply(context.Context, Update) error
	Images(context.Context) ([]Image, error)
	// SetOriginals records the original address for each image address.
	SetOriginals(context.Context, map[string]string) error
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

// Result counts what a refresh did to posts and pages. The other places are not counted: some
// are read every time, whether they changed or not.
type Result struct {
	Added, Updated, Removed, Unchanged int
}

// Refresh brings the index up to date with the site. It reads only documents whose time of
// change differs from the index, unless full is set or the index was made with a key that sees
// more or less. If a document cannot be read the index is left as it was. It always reads the
// written documents: a site can keep its times in whole seconds, and then a second change in the
// same second does not show.
//
// It then looks up the original file of each image that has none recorded, or of every image
// if full is set. One that cannot be checked stays unknown until the next refresh.
func Refresh(ctx context.Context, src Source, idx Index, full bool, now time.Time, written ...Ref) (Result, error) {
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
		count := &res.Unchanged
		switch {
		case !known:
			count = &res.Added
		case full || s.UpdatedAt.IsZero() || !at.Equal(s.UpdatedAt) || slices.Contains(written, s.Ref):
			count = &res.Updated
		}
		if count != &res.Unchanged {
			fetch = append(fetch, s.Ref)
		}
		if s.Kind.IsArticle() {
			*count++
		}
	}
	for ref := range old.Documents {
		if !listed[ref] {
			up.Remove = append(up.Remove, ref)
			if ref.Kind.IsArticle() {
				res.Removed++
			}
		}
	}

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
	return res, findOriginals(ctx, src, idx, full)
}

const (
	// originalWorkers is how many images are looked up at once: enough to be quick, few
	// enough to be polite to a small server.
	originalWorkers = 6
	// originalFailures is when to stop trying, so that a site whose images cannot be reached
	// does not cost a timeout for each one.
	originalFailures = 20
)

func findOriginals(ctx context.Context, src Source, idx Index, all bool) error {
	images, err := idx.Images(ctx)
	if err != nil {
		return err
	}
	todo := make(chan string)
	found := map[string]string{}
	failures := 0
	var mu sync.Mutex
	var workers sync.WaitGroup
	var once sync.Once
	var fault any
	// A panic in a lookup is raised again below, where the caller can recover from it.
	lookUp := func(u string) (original string, err error) {
		defer func() {
			if p := recover(); p != nil {
				once.Do(func() { fault = p })
				err = errors.New("the lookup failed")
			}
		}()
		return src.Original(ctx, u)
	}
	for range originalWorkers {
		workers.Go(func() {
			for u := range todo {
				original, err := lookUp(u)
				mu.Lock()
				if err != nil {
					failures++
				} else {
					found[u] = original
				}
				mu.Unlock()
			}
		})
	}
	for _, i := range images {
		mu.Lock()
		stop := failures >= originalFailures
		mu.Unlock()
		if stop || ctx.Err() != nil {
			break
		}
		if all || i.Original == "" {
			todo <- i.URL
		}
	}
	close(todo)
	workers.Wait()
	if fault != nil {
		panic(fault)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return idx.SetOriginals(ctx, found)
}

// Coverage says how much of the site an index knows.
type Coverage struct {
	RefreshedAt    time.Time
	SeesEverything bool
	// BeyondPosts is false for an index made by a version that read only posts and pages.
	BeyondPosts bool
	// Documents counts posts and pages, and Unread those that were not read completely.
	Documents int
	Unread    int
	// NotRead names the other places that the key may not read, such as "newsletters".
	NotRead string
}

// ProvesUnused reports whether an image with no uses in the index is really unused. Anything
// short of a complete read leaves room for a use that was not seen.
func (c Coverage) ProvesUnused() bool {
	return !c.RefreshedAt.IsZero() && c.SeesEverything && c.BeyondPosts && c.Unread == 0 && c.NotRead == ""
}

// Image is an image the index knows and how often it is used.
type Image struct {
	// URL is the address that content uses. Use it to find or change uses.
	URL string
	// Original is the address of the file as it was uploaded, often larger than the one at
	// URL. Anything that looks at the picture itself must use this one. It equals URL if there
	// is no other file, and is empty if that is not known yet.
	Original string
	Uses     int
	// Decorative is the owner's decision that the image needs no alt text. The site cannot
	// record it, so it exists only in the index.
	Decorative bool
}

// Placement is one use of an image and the document it is in. Document.Images is not filled.
type Placement struct {
	Document Document
	Use      ImageUse
}
