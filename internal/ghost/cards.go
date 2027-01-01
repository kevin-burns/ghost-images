package ghost

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/kevin-burns/ghost-images/internal/library"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	gmhtml "github.com/yuin/goldmark/renderer/html"
	gmtext "github.com/yuin/goldmark/text"
	"golang.org/x/net/html"
)

// In an HTML or Markdown card the alt text is part of what the author typed. Nothing here is
// trusted to have found it until the card, with another text in that place, reads back the
// same but for that one alt text.

// spot is a place in a card's text that may hold an alt text, and how a text is written there.
type spot struct {
	from, to int
	encode   func(string) string
	text     string // what to write there, once chosen
	markdown bool   // the text of a Markdown image, which is written as it is
}

// cardImage is an image in a card whose alt text can be changed.
type cardImage struct {
	n    int // its place among all the images of the card
	use  library.ImageUse
	spot spot
}

const probe = "ghostimagesprobe"

// readCard reads the images of a card as the rest of this package does.
func readCard(kind, src string) (uses, error) {
	var found uses
	err := found.walkLexical(node{Type: kind, HTML: src, Markdown: src})
	return found, err
}

// cardPage returns the HTML of a card.
func cardPage(kind, src string) (string, error) {
	if kind == "html" {
		return src, nil
	}
	var b bytes.Buffer
	// As in walkLexical.
	md := goldmark.New(goldmark.WithRendererOptions(gmhtml.WithUnsafe()))
	if err := md.Convert([]byte(src), &b); err != nil {
		return "", fmt.Errorf("render markdown card: %w", err)
	}
	return b.String(), nil
}

// editableInCard returns the images of a card whose alt text has one place that can be told
// apart with certainty.
func editableInCard(kind, src string) ([]cardImage, error) {
	before, err := readCard(kind, src)
	if err != nil || len(before) == 0 {
		return nil, err
	}
	rest, err := withoutAlts(kind, src)
	if err != nil {
		return nil, err
	}
	var groups [][]spot
	if kind == "html" {
		for _, s := range tagSpots(src) {
			groups = append(groups, []spot{s})
		}
	} else {
		groups = markdownSpots(src)
	}
	var found []cardImage
	claims := map[int]int{}
	// One render for each place: a card with thousands of images would be slow.
	for _, group := range groups {
		var fits []cardImage
		for _, s := range group {
			changed := src[:s.from] + s.encode(probe) + src[s.to:]
			after, err := readCard(kind, changed)
			if err != nil || len(after) != len(before) {
				continue
			}
			var differ []int
			for i := range after {
				if !sameUse(after[i], before[i]) {
					differ = append(differ, i)
				}
			}
			if len(differ) != 1 {
				continue
			}
			n := differ[0]
			want := before[n]
			want.Alt = probe
			if want.Role != library.RoleContent || !sameUse(after[n], want) {
				continue
			}
			if now, err := withoutAlts(kind, changed); err != nil || now != rest {
				continue
			}
			fits = append(fits, cardImage{n, before[n], s})
		}
		if len(fits) == 1 {
			claims[fits[0].n]++
			found = append(found, fits[0])
		}
	}
	found = slices.DeleteFunc(found, func(c cardImage) bool { return claims[c.n] > 1 })
	slices.SortFunc(found, func(a, b cardImage) int { return a.n - b.n })
	return found, nil
}

// sameUse compares what an alt text must not change; the text around an image holds none.
func sameUse(a, b library.ImageUse) bool {
	return a.URL == b.URL && a.Role == b.Role && a.Alt == b.Alt && a.Caption == b.Caption
}

// checkCard says whether changed differs from src in the alt texts of want and in no other way.
func checkCard(kind, src, changed string, want map[int]string) error {
	refused := errors.New("the new text cannot be put into the card without changing more than the alt text")
	before, err := readCard(kind, src)
	if err != nil {
		return err
	}
	after, err := readCard(kind, changed)
	if err != nil {
		return err
	}
	if len(after) != len(before) {
		return refused
	}
	for i, w := range before {
		if t, ok := want[i]; ok {
			w.Alt = strings.TrimSpace(t)
		}
		if !sameUse(after[i], w) {
			return refused
		}
	}
	was, err := withoutAlts(kind, src)
	if err != nil {
		return err
	}
	now, err := withoutAlts(kind, changed)
	if err != nil {
		return err
	}
	if was != now {
		return refused
	}
	return nil
}

// tokens calls f for each token of src with the bytes it came from. It reads inside <noscript>,
// as readHTML does.
func tokens(src string, f func(kind html.TokenType, name string, from, to int)) {
	z := html.NewTokenizer(strings.NewReader(src))
	at := 0
	for {
		kind := z.Next()
		from := at
		at += len(z.Raw())
		if kind == html.ErrorToken {
			f(kind, "", from, len(src))
			return
		}
		name := ""
		if kind == html.StartTagToken || kind == html.SelfClosingTagToken || kind == html.EndTagToken {
			n, _ := z.TagName()
			name = string(n)
		}
		if name == "noscript" {
			z.NextIsNotRawText()
		}
		f(kind, name, from, at)
	}
}

// withoutAlts returns the page of a card with the alt attributes of its images left out, so
// that two versions can be compared.
func withoutAlts(kind, src string) (string, error) {
	page, err := cardPage(kind, src)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	tokens(page, func(t html.TokenType, name string, from, to int) {
		tag := page[from:to]
		if name != "img" || t == html.EndTagToken {
			b.WriteString(tag)
			return
		}
		z := html.NewTokenizer(strings.NewReader(tag))
		z.Next()
		token := z.Token()
		token.Attr = slices.DeleteFunc(token.Attr, func(a html.Attribute) bool { return a.Key == "alt" })
		b.WriteString(token.String())
	})
	return b.String(), nil
}

// tagSpots returns the place of the alt text in each <img> tag.
func tagSpots(src string) []spot {
	var out []spot
	templates := 0
	tokens(src, func(t html.TokenType, name string, from, to int) {
		switch {
		case name == "template" && t == html.StartTagToken:
			templates++
		case name == "template" && t == html.EndTagToken:
			templates--
		case name == "img" && t != html.EndTagToken && templates <= 0:
			if s, ok := altSpot(src[from:to]); ok {
				s.from, s.to = s.from+from, s.to+from
				out = append(out, s)
			}
		}
	})
	return out
}

const tagSpace = " \t\n\r\f"

// altSpot finds the alt text in one <img> tag, splitting attributes as the tokenizer does.
func altSpot(tag string) (spot, bool) {
	const name = len("<img")
	if len(tag) <= name || !strings.EqualFold(tag[:name], "<img") || tag[len(tag)-1] != '>' {
		return spot{}, false
	}
	skip := func(i int, set string) int {
		for i < len(tag) && strings.IndexByte(set, tag[i]) >= 0 {
			i++
		}
		return i
	}
	until := func(i int, set string) int {
		for i < len(tag) && strings.IndexByte(set, tag[i]) < 0 {
			i++
		}
		return i
	}
	for i := name; ; {
		i = skip(i, tagSpace+"/")
		if i >= len(tag)-1 {
			break
		}
		end := until(i+1, tagSpace+"/>=")
		isAlt := strings.EqualFold(tag[i:end], "alt")
		i = skip(end, tagSpace)
		// Without a value the text goes after the name.
		s := spot{from: end, to: end, encode: func(t string) string { return `="` + escapeAttr(t, '"') + `"` }}
		if i < len(tag) && tag[i] == '=' {
			i = skip(i+1, tagSpace)
			if i >= len(tag) {
				return spot{}, false
			}
			if q := tag[i]; q == '"' || q == '\'' {
				n := strings.IndexByte(tag[i+1:], q)
				if n < 0 {
					return spot{}, false
				}
				s = spot{from: i + 1, to: i + 1 + n, encode: func(t string) string { return escapeAttr(t, q) }}
				i += n + 2
			} else {
				v := until(i, tagSpace+">")
				s = spot{from: i, to: v, encode: func(t string) string { return `"` + escapeAttr(t, '"') + `"` }}
				i = v
			}
		}
		if isAlt {
			return s, true
		}
	}
	return spot{from: name, to: name, encode: func(t string) string { return ` alt="` + escapeAttr(t, '"') + `"` }}, true
}

// escapeAttr writes s for an attribute in quotes of the given kind. Line breaks are written as
// references, so that a blank line cannot end a block of HTML in Markdown.
func escapeAttr(s string, quote byte) string {
	q, ref := `"`, "&quot;"
	if quote == '\'' {
		q, ref = "'", "&#39;"
	}
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", "\n", "&#10;", "\r", "&#13;", q, ref).Replace(s)
}

var errMarkdown = errors.New("part of this text would be read as formatting by Markdown; change the text, or the image in the editor")

var entity = regexp.MustCompile(`&(#[0-9]+|#[xX][0-9a-fA-F]+|[a-zA-Z][a-zA-Z0-9]*);`)

// plainInMarkdown says whether both renderers read s between the brackets of an image as it is.
// Nothing can be escaped there: Ghost's renderer, markdown-it, drops an escaped character and an
// entity from an alt text.
func plainInMarkdown(s string) bool {
	if strings.ContainsAny(s, "\\`*[]~^|<\n\r") || strings.Contains(s, "==") {
		return false
	}
	// An underscore is only text inside a word.
	runes := []rune(s)
	word := func(i int) bool {
		return i >= 0 && i < len(runes) && (unicode.IsLetter(runes[i]) || unicode.IsNumber(runes[i]))
	}
	for i, r := range runes {
		if r == '_' && (!word(i-1) || !word(i+1)) {
			return false
		}
	}
	return !slices.ContainsFunc(entity.FindAllString(s, -1), func(e string) bool { return html.UnescapeString(e) != e })
}

// inTable writes a tag of a Markdown card so that it can stand in a table: Ghost's Markdown has
// them, and there a | ends a cell.
func inTable(s spot) spot {
	encode := s.encode
	s.encode = func(t string) string { return strings.ReplaceAll(encode(t), "|", "&#124;") }
	return s
}

func asItIs(s string) string { return s }

// maxLabel is over the longest text Markdown allows between brackets.
const maxLabel = 1000

// markdownSpots returns, for each image, the places its alt text could be: the inline images
// and the <img> tags in raw HTML. A reference-style image has no place.
func markdownSpots(src string) [][]spot {
	source := []byte(src)
	var out [][]spot
	var raw []gmtext.Segment // runs of HTML without a gap
	add := func(lines ...gmtext.Segment) {
		for _, l := range lines {
			if n := len(raw); n > 0 && raw[n-1].Stop == l.Start {
				raw[n-1].Stop = l.Stop
			} else {
				raw = append(raw, l)
			}
		}
	}
	// The walker returns no error, so neither does Walk.
	_ = ast.Walk(goldmark.New().Parser().Parse(gmtext.NewReader(source)), func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		switch n := n.(type) {
		case *ast.Image:
			// The text starts after "![". Where it ends is tried out: at each "](".
			from := n.Pos() + 2
			if n.Reference != nil || from < 2 || from > len(src) || src[from-2:from] != "![" {
				break
			}
			var group []spot
			for i := from; i+1 < len(src) && i-from <= maxLabel; i++ {
				if src[i] == ']' && src[i+1] == '(' {
					group = append(group, spot{from: from, to: i, encode: asItIs, markdown: true})
				}
			}
			out = append(out, group)
		case *ast.RawHTML:
			add(n.Segments.Sliced(0, n.Segments.Len())...)
		case *ast.HTMLBlock:
			add(n.Lines().Sliced(0, n.Lines().Len())...)
			if n.HasClosure() {
				add(n.ClosureLine)
			}
		}
		return ast.WalkContinue, nil
	})
	for _, r := range raw {
		for _, s := range tagSpots(src[r.Start:r.Stop]) {
			s.from, s.to = s.from+r.Start, s.to+r.Start
			out = append(out, []spot{inTable(s)})
		}
	}
	return out
}

// cardChange is what to do to one card: the places to write, and the new text for each image.
type cardChange struct {
	spots []spot
	want  map[int]string
}

// rewriteCard returns the JSON string token with the changes made in the text it holds. Only
// the characters that change are encoded anew.
func rewriteCard(kind string, token []byte, src string, c cardChange) ([]byte, error) {
	slices.SortFunc(c.spots, func(a, b spot) int { return b.from - a.from })
	offsets := rawOffsets(token)
	out, changed := slices.Clone(token), src
	last := len(src)
	for _, s := range c.spots {
		from, ok := offsets[s.from]
		to, ok2 := offsets[s.to]
		if !ok || !ok2 || s.to > last {
			return nil, errors.New("the place of the alt text in the card is not certain")
		}
		last = s.from
		quoted, err := quote(s.text)
		if err != nil {
			return nil, err
		}
		out = slices.Replace(out, from, to, quoted[1:len(quoted)-1]...)
		changed = changed[:s.from] + s.text + changed[s.to:]
	}
	var decoded string
	if json.Unmarshal(out, &decoded) != nil || decoded != changed {
		return nil, errors.New("the card cannot be written back as it was")
	}
	return out, checkCard(kind, src, changed, c.want)
}

// rawOffsets maps positions in a decoded JSON string to positions in its token, quotes and all.
func rawOffsets(token []byte) map[int]int {
	out := map[int]int{}
	at := 0
	for i := 1; i < len(token)-1; {
		out[at] = i
		r, size := utf8.DecodeRune(token[i:])
		width, n := size, size
		switch {
		case r == '\\' && token[i+1] == 'u':
			r, n = hexRune(token[i:]), 6
			if utf16.IsSurrogate(r) {
				pair := utf16.DecodeRune(r, hexRune(token[i+n:]))
				if pair != utf8.RuneError {
					r, n = pair, 12
				} else {
					r = utf8.RuneError
				}
			}
			width = utf8.RuneLen(r)
		case r == '\\':
			width, n = 1, 2
		case r == utf8.RuneError && size == 1:
			width = utf8.RuneLen(r)
		}
		at, i = at+width, i+n
	}
	out[at] = len(token) - 1
	return out
}

// hexRune reads a \uXXXX escape, or returns -1.
func hexRune(b []byte) rune {
	if len(b) < 6 || b[0] != '\\' || b[1] != 'u' {
		return -1
	}
	v, err := strconv.ParseUint(string(b[2:6]), 16, 16)
	if err != nil {
		return -1
	}
	return rune(v)
}
