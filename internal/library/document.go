package library

import "time"

// Kind is the sort of content a document is.
type Kind string

const (
	KindPost Kind = "post"
	KindPage Kind = "page"
)

// Document is one post or page and the images it uses.
type Document struct {
	ID        string
	Kind      Kind
	Title     string
	URL       string
	Status    string
	UpdatedAt time.Time
	Images    []ImageUse
	// Unread says why some images may be missing from Images. Empty means the whole
	// document was read. An audit must report unread documents, not count them as clean.
	Unread string
}
