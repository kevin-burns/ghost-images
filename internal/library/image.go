// Package library holds what ghost-images knows about the images on a site, in terms that do
// not depend on any one CMS. Adapters such as internal/ghost translate into these types.
package library

import (
	"net/url"
	"path"
)

// Role says how an image came to be on a page. Audits need it: only some images have alt text
// that an author can set.
type Role string

const (
	// RoleContent is an image the author placed in the text. Its alt text is the author's.
	RoleContent Role = "content"
	// RoleFeature is the document's feature image. Its alt text is the author's.
	RoleFeature Role = "feature"
	// RoleOpenGraph and RoleTwitter are the images set for social cards. They have no alt text.
	RoleOpenGraph Role = "og-image"
	RoleTwitter   Role = "twitter-image"
	// RoleCard is an image inside a card whose alt text the CMS fixes, such as a header
	// background or a video thumbnail. An author cannot set its alt text.
	RoleCard Role = "card"
	// RoleLinkPreview is an icon or thumbnail fetched from a linked page.
	RoleLinkPreview Role = "link-preview"

	// The images of a tag, an author, a newsletter and the site have no alt text either.
	RoleTag     Role = "tag-image"
	RoleProfile Role = "profile-image"
	RoleCover   Role = "cover-image"
	RoleHeader  Role = "header-image"
	RoleLogo    Role = "logo"
	RoleIcon    Role = "icon"
)

// HasAltText reports whether an author can set the alt text of an image in this role.
func (r Role) HasAltText() bool { return r == RoleContent || r == RoleFeature }

// ImageUse is one appearance of an image in one piece of content.
type ImageUse struct {
	// URL identifies the upload, as the content refers to it: every resized copy of one upload
	// has the same URL. It is not always the best file there is; see Image.Original.
	URL string
	// Alt is empty when the alt text is missing or blank. Ghost writes alt="" for both, so
	// they cannot be told apart.
	Alt string
	// Caption is plain text, without markup.
	Caption string
	Role    Role
	// Context is the text around the image. It is set when a document is read from its site. An
	// index does not keep it, because it can come from a draft.
	Context Context
}

// Context is what the author wrote around an image, as plain text. It says what the image is
// there for. Any part can be empty, and long parts are cut.
type Context struct {
	Heading string // the nearest heading above
	Before  string // the passage before the image, if it is under the same heading
	After   string // the passage after it, if no heading comes first; for a feature image, the first one
}

// FileName returns the name of the file at imageURL as a person would write it.
func FileName(imageURL string) string {
	u, err := url.Parse(imageURL)
	if err != nil {
		return path.Base(imageURL)
	}
	return path.Base(u.Path)
}
