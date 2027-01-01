package ghost

import (
	"net/url"
	"path"
	"strings"
)

// thumbnailWidth is one of the widths that Ghost's own themes use.
const thumbnailWidth = "size/w600/"

// Thumbnail returns the address of a small copy of an upload, which Ghost makes when it is
// first asked for. A site that has no such size redirects to the full file. Only the kinds of
// file that are certainly resized are changed; SVG and GIF are left as they are.
func Thumbnail(imageURL string) string {
	u, err := url.Parse(imageURL)
	if err != nil {
		return imageURL
	}
	before, after, ok := strings.Cut(u.EscapedPath(), uploads)
	if !ok || strings.HasPrefix(after, "size/") {
		return imageURL
	}
	switch strings.ToLower(path.Ext(after)) {
	case ".jpg", ".jpeg", ".png", ".webp":
	default:
		return imageURL
	}
	resized := before + uploads + thumbnailWidth + after
	return strings.Replace(imageURL, u.EscapedPath(), resized, 1)
}
