package library

import "time"

// Kind is the sort of content a document is.
type Kind string

const (
	KindPost Kind = "post"
	KindPage Kind = "page"

	// The other places where a site uses images. Their images have no alt text to set.
	KindTag        Kind = "tag"
	KindAuthor     Kind = "author"
	KindNewsletter Kind = "newsletter"
	// KindSite is the settings of the site: its logo, icon, cover and social cards.
	KindSite Kind = "site"
)

// IsArticle reports whether a document is a post or page.
func (k Kind) IsArticle() bool { return k == KindPost || k == KindPage }

// Document is one post or page, or another place on the site, and the images it uses.
type Document struct {
	ID    string
	Kind  Kind
	Title string
	URL   string
	// Status is only for a post or page.
	Status string
	// UpdatedAt is zero if the site does not say.
	UpdatedAt time.Time
	Images    []ImageUse
	// Unread says why some images may be missing from Images. Empty means the whole
	// document was read. An audit must report unread documents, not count them as clean.
	Unread string
}
