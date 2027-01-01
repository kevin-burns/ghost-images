// Package ghost is the adapter for Ghost. Everything that knows Ghost's markup, card names,
// URL layout or API lives here, and only library types leave it.
package ghost

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"github.com/kevin-burns/ghost-images/internal/library"
	"github.com/yuin/goldmark"
	gmhtml "github.com/yuin/goldmark/renderer/html"
	"golang.org/x/net/html"
)

// sizedPath matches the segments Ghost adds for a resized copy, for example
// /content/images/size/w600h400/format/webp/2026/10/a.jpg.
var sizedPath = regexp.MustCompile(`(/content/images/)size/w\d+(?:h\d+)?/(?:format/\w+/)?`)

// UploadURL maps the URL of a resized copy to the URL of the upload it was made from.
func UploadURL(u string) string {
	loc := sizedPath.FindStringSubmatchIndex(u)
	if loc == nil {
		return u
	}
	return u[:loc[3]] + u[loc[1]:]
}

// uses collects image uses in document order.
type uses []library.ImageUse

func (us *uses) add(src, alt, caption string, role library.Role) {
	src = strings.TrimSpace(src)
	if src == "" || strings.HasPrefix(src, "data:") {
		return
	}
	u := library.ImageUse{URL: UploadURL(src), Role: role}
	if role.HasAltText() {
		u.Alt, u.Caption = strings.TrimSpace(alt), caption
	}
	*us = append(*us, u)
}

// resolve makes relative addresses absolute, so that /content/images/a.jpg in an HTML card is
// the same image as its full address elsewhere.
func (us uses) resolve(page string) {
	base, err := url.Parse(page)
	if err != nil || !base.IsAbs() {
		return
	}
	for i := range us {
		if u, err := url.Parse(us[i].URL); err == nil && !u.IsAbs() {
			us[i].URL = base.ResolveReference(u).String()
		}
	}
}

// cardRoles lists the cards whose images are not the author's to describe: Ghost writes a
// fixed alt text for them ("", "CTA Image", "audio-thumbnail") or none at all.
var cardRoles = map[string]library.Role{
	"kg-bookmark-card": library.RoleLinkPreview,
	"kg-cta-card":      library.RoleCard,
	"kg-product-card":  library.RoleCard,
	"kg-signup-card":   library.RoleCard,
	"kg-header-card":   library.RoleCard,
	"kg-audio-card":    library.RoleCard,
	"kg-video-card":    library.RoleCard,
}

// imagesInHTML finds the images in a post's rendered html field. Resized copies in srcset are
// not separate uses.
func imagesInHTML(src string) ([]library.ImageUse, error) {
	p, err := readHTML(src)
	return p.uses, err
}

func readHTML(src string) (page, error) {
	// With scripting off, the parser reads inside <noscript>, where lazy loaders put the image.
	doc, err := html.ParseWithOptions(strings.NewReader(src), html.ParseOptionEnableScripting(false))
	if err != nil {
		return page{}, fmt.Errorf("parse post html: %w", err)
	}
	var p page
	p.walk(doc, library.RoleContent, "", false)
	for i := range p.uses {
		if p.uses[i].Role == library.RoleContent {
			p.uses[i].Context = p.around(p.at[i])
		}
	}
	return p, nil
}

// opening returns the first passage, which is the text nearest to a feature image.
func (p *page) opening() string {
	for _, b := range p.passages {
		if !b.heading {
			return firstPart(b.text)
		}
	}
	return ""
}

// page collects the images and the text of a post in reading order.
type page struct {
	uses     uses
	at       []int // for each use, how many passages come before it
	passages []passage
}

type passage struct {
	text    string
	heading bool
}

func (p *page) add(src, alt, caption string, role library.Role) {
	p.uses.add(src, alt, caption, role)
	if len(p.at) < len(p.uses) {
		p.at = append(p.at, len(p.passages))
	}
}

// around returns the text around a place in the page.
func (p *page) around(at int) library.Context {
	var c library.Context
	before, after := p.passages[:at], p.passages[at:]
	if len(before) > 0 && !before[len(before)-1].heading {
		c.Before = before[len(before)-1].text
		if r := []rune(c.Before); len(r) > maxPassage {
			c.Before = string(r[len(r)-maxPassage:]) // the end is nearest to the image
		}
	}
	for _, b := range slices.Backward(before) {
		if b.heading {
			c.Heading = b.text
			break
		}
	}
	if len(after) > 0 && !after[0].heading {
		c.After = firstPart(after[0].text)
	}
	return c
}

func firstPart(s string) string {
	if r := []rune(s); len(r) > maxPassage {
		return string(r[:maxPassage])
	}
	return s
}

// maxPassage is in characters. It holds a long paragraph.
const maxPassage = 1000

func isHeading(n *html.Node) bool {
	return len(n.Data) == 2 && n.Data[0] == 'h' && n.Data[1] >= '1' && n.Data[1] <= '6'
}

func isPassage(n *html.Node) bool {
	return n.Data == "p" || n.Data == "li" || n.Data == "blockquote" || isHeading(n)
}

// walk reads n and everything in it. Inside a passage, inner ones are not passages of their own.
func (p *page) walk(n *html.Node, role library.Role, caption string, inPassage bool) {
	if n.Type == html.ElementNode {
		for _, class := range strings.Fields(attr(n, "class")) {
			if r, ok := cardRoles[class]; ok {
				role = r
			}
		}
		if role == library.RoleContent && !inPassage && isPassage(n) {
			inPassage = true
			if s := text(n); s != "" {
				p.passages = append(p.passages, passage{s, isHeading(n)})
			}
		}
		switch n.Data {
		case "figure":
			inPassage = true // its text is the caption
			caption = figcaption(n)
			// A video's still image is only in these attributes and a CSS background.
			still := attr(n, "data-kg-custom-thumbnail")
			if still == "" {
				still = attr(n, "data-kg-thumbnail")
			}
			p.add(still, "", "", library.RoleCard)
		case "img":
			p.add(attr(n, "src"), attr(n, "alt"), caption, role)
		default:
			// The first version of the header card sets its image as a CSS background.
			p.add(attr(n, "data-kg-background-image"), "", "", library.RoleCard)
		}
	}
	for c := range n.ChildNodes() {
		p.walk(c, role, caption, inPassage)
	}
}

func attr(n *html.Node, name string) string {
	for _, a := range n.Attr {
		if a.Key == name {
			return a.Val
		}
	}
	return ""
}

func figcaption(n *html.Node) string {
	for d := range n.Descendants() {
		if d.Type == html.ElementNode && d.Data == "figcaption" {
			return text(d)
		}
	}
	return ""
}

// text returns the text under n with runs of white space collapsed. Lines and paragraphs are
// kept apart.
func text(n *html.Node) string {
	var b strings.Builder
	for d := range n.Descendants() {
		switch {
		case d.Type == html.TextNode:
			b.WriteString(d.Data)
		case d.Type == html.ElementNode && (d.Data == "br" || isPassage(d)):
			b.WriteByte(' ')
		}
	}
	return strings.Join(strings.Fields(b.String()), " ")
}

// imagesInLexical finds the images in a post's lexical field, the editor's own format. It
// covers every card in Ghost's kg-default-nodes that stores an image; a card Ghost adds later
// is not seen here until it is added. An empty document has no images.
func imagesInLexical(src string) ([]library.ImageUse, error) {
	if src == "" {
		return nil, nil
	}
	var doc struct {
		Root *node `json:"root"`
	}
	if err := json.Unmarshal([]byte(src), &doc); err != nil {
		return nil, fmt.Errorf("parse post lexical: %w", err)
	}
	if doc.Root == nil {
		return nil, errors.New("parse post lexical: no root node")
	}
	var found uses
	if err := found.walkLexical(*doc.Root); err != nil {
		return nil, err
	}
	return found, nil
}

// node is a Lexical node with the fields of every card that holds an image. The type field
// says which of them apply.
type node struct {
	Type     string `json:"type"`
	Children []node `json:"children"`

	Src     string `json:"src"`
	Alt     string `json:"alt"`
	Caption string `json:"caption"`
	Images  []struct {
		Src string `json:"src"`
		Alt string `json:"alt"`
	} `json:"images"`

	HTML     string `json:"html"`
	Markdown string `json:"markdown"`

	BackgroundImageSrc string `json:"backgroundImageSrc"`
	ProductImageSrc    string `json:"productImageSrc"`
	ImageURL           string `json:"imageUrl"`
	ThumbnailSrc       string `json:"thumbnailSrc"`
	CustomThumbnailSrc string `json:"customThumbnailSrc"`
	Metadata           struct {
		Icon      string `json:"icon"`
		Thumbnail string `json:"thumbnail"`
	} `json:"metadata"`
}

func (us *uses) walkLexical(n node) error {
	switch n.Type {
	case "image", "gallery":
		caption, err := plainText(n.Caption)
		if err != nil {
			return err
		}
		if n.Type == "image" {
			us.add(n.Src, n.Alt, caption, library.RoleContent)
		}
		for _, img := range n.Images {
			us.add(img.Src, img.Alt, caption, library.RoleContent)
		}
	case "html":
		if err := us.addHTML(n.HTML); err != nil {
			return err
		}
	case "markdown":
		var b bytes.Buffer
		// The output is only parsed for images, never shown, so raw HTML is safe to keep.
		md := goldmark.New(goldmark.WithRendererOptions(gmhtml.WithUnsafe()))
		if err := md.Convert([]byte(n.Markdown), &b); err != nil {
			return fmt.Errorf("render markdown card: %w", err)
		}
		if err := us.addHTML(b.String()); err != nil {
			return err
		}
	case "bookmark":
		us.add(n.Metadata.Icon, "", "", library.RoleLinkPreview)
		us.add(n.Metadata.Thumbnail, "", "", library.RoleLinkPreview)
	case "header", "signup":
		us.add(n.BackgroundImageSrc, "", "", library.RoleCard)
	case "product":
		us.add(n.ProductImageSrc, "", "", library.RoleCard)
	case "call-to-action":
		us.add(n.ImageURL, "", "", library.RoleCard)
	case "audio", "video":
		still := n.CustomThumbnailSrc
		if still == "" {
			still = n.ThumbnailSrc
		}
		us.add(still, "", "", library.RoleCard)
	}
	for _, c := range n.Children {
		if err := us.walkLexical(c); err != nil {
			return err
		}
	}
	return nil
}

func (us *uses) addHTML(src string) error {
	found, err := imagesInHTML(src)
	*us = append(*us, found...)
	return err
}

func plainText(src string) (string, error) {
	doc, err := html.Parse(strings.NewReader(src))
	if err != nil {
		return "", fmt.Errorf("parse caption: %w", err)
	}
	return text(doc), nil
}
