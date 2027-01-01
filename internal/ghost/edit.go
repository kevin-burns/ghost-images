package ghost

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"github.com/kevin-burns/ghost-images/internal/change"
	"github.com/kevin-burns/ghost-images/internal/library"
)

// Ghost ids are MongoDB ids. Nothing else may go into a request path.
var idShape = regexp.MustCompile(`^[0-9a-f]{24}$`)

// Reader reads one document at a time, as it is before a change. It cannot write.
type Reader struct {
	c     *Client
	cards bool // also the alt texts in HTML and Markdown cards
}

// Editor reads documents and changes the alt text in them.
type Editor struct{ Reader }

var (
	_ change.Reader = (*Reader)(nil)
	_ change.Writer = (*Editor)(nil)
)

// NewReader is like Connect, but takes no Content API key: it cannot see a document as it is
// stored, which planning a change needs. With cards, which needs the user's permission, the
// images in HTML and Markdown cards can be edited too.
func NewReader(siteURL string, key Key, cards bool) (*Reader, error) {
	if key.parts != nil && !key.isAdmin() {
		return nil, errors.New("changing a site needs an Admin API key or a staff access token, not a Content API key")
	}
	c, err := Connect(siteURL, key)
	if err != nil {
		return nil, err
	}
	return &Reader{c, cards}, nil
}

// NewEditor is like NewReader, for a caller that also writes.
func NewEditor(siteURL string, key Key, cards bool) (*Editor, error) {
	r, err := NewReader(siteURL, key, cards)
	if err != nil {
		return nil, err
	}
	return &Editor{*r}, nil
}

// Read implements change.Reader.
func (r *Reader) Read(ctx context.Context, ref library.Ref) (change.Post, error) {
	resource, err := resourceOf(ref)
	if err != nil {
		return change.Post{}, err
	}
	answer, err := r.c.send(ctx, http.MethodGet, resource+"/"+ref.ID, formats(), nil)
	if err != nil {
		return change.Post{}, fmt.Errorf("read the %s: %w", ref.Kind, mark(err))
	}
	return postFrom(answer, resource, ref, r.cards)
}

// Check implements change.Reader.
func (r *Reader) Check(post change.Post, edit change.Edit) error {
	_, _, err := r.request(post, []change.Edit{edit})
	return err
}

// request returns the path and the body of the request that makes the edits.
func (r *Reader) request(post change.Post, edits []change.Edit) (string, []byte, error) {
	ref := library.Ref{Kind: post.Kind, ID: post.ID}
	resource, err := resourceOf(ref)
	if err != nil {
		return "", nil, err
	}
	fields, err := changes(post.Raw, ref, edits, r.cards)
	if err != nil {
		return "", nil, err
	}
	var body bytes.Buffer
	enc := json.NewEncoder(&body)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(map[string]any{resource: []any{fields}}); err != nil {
		return "", nil, fmt.Errorf("build the request: %w", err)
	}
	return resource + "/" + ref.ID, body.Bytes(), nil
}

// Write implements change.Writer. The request holds the time Ghost sent, so that Ghost can
// refuse a change to newer text, and the fields that change.
func (e *Editor) Write(ctx context.Context, post change.Post, edits []change.Edit) (change.Post, error) {
	path, body, err := e.request(post, edits)
	if err != nil {
		return change.Post{}, refused{err}
	}
	ref := library.Ref{Kind: post.Kind, ID: post.ID}
	answer, err := e.c.send(ctx, http.MethodPut, path, formats(), body)
	if err != nil {
		return change.Post{}, fmt.Errorf("write the %s: %w", ref.Kind, mark(err))
	}
	resource, _, _ := strings.Cut(path, "/")
	after, err := postFrom(answer, resource, ref, e.cards)
	if err != nil {
		return change.Post{}, fmt.Errorf("the site accepted the change, but its answer cannot be used: %w", err)
	}
	return after, nil
}

// refused marks an error after which nothing can have been written.
type refused struct{ error }

func (r refused) Unwrap() error { return r.error }

func (refused) Is(target error) bool { return target == change.ErrRefused }

func formats() url.Values { return url.Values{"formats": {"html,lexical"}} }

func resourceOf(ref library.Ref) (string, error) {
	if !idShape.MatchString(ref.ID) {
		return "", errors.New("not a Ghost id")
	}
	for _, r := range resources {
		if r.kind == ref.Kind {
			return r.name, nil
		}
	}
	return "", fmt.Errorf("unknown kind of document %q", ref.Kind)
}

// mark says what a status means to the change package.
func mark(err error) error {
	if se, ok := errors.AsType[*statusError](err); ok {
		switch {
		case se.code == http.StatusNotFound:
			return refused{fmt.Errorf("%w (%w)", change.ErrGone, err)}
		case se.code == http.StatusConflict:
			return refused{fmt.Errorf("%w (%w)", change.ErrConflict, err)}
		case se.code >= 400 && se.code < 500:
			return refused{err}
		}
	}
	return err
}

func postFrom(answer []byte, resource string, ref library.Ref, cards bool) (change.Post, error) {
	var wrapped map[string]json.RawMessage
	var all []json.RawMessage
	if json.Unmarshal(answer, &wrapped) != nil || json.Unmarshal(wrapped[resource], &all) != nil || len(all) != 1 {
		return change.Post{}, errors.New("the answer is not one document from Ghost; is a login page or proxy in front of the site?")
	}
	s, err := parseStored(all[0], ref)
	if err != nil {
		return change.Post{}, err
	}
	found, slots, err := s.editable(cards)
	if err != nil {
		return change.Post{}, err
	}
	var inCards []library.ImageUse
	for i, at := range slots {
		if at.card != nil {
			inCards = append(inCards, found[i])
		}
	}
	return change.Post{Document: s.document(ref.Kind), Editable: found, InCards: inCards, Cards: cards, Raw: all[0]}, nil
}

// stored is a post or page as it is read before a change.
type stored struct {
	item
	Lexical string // empty for a post older than the Lexical editor
	updated json.RawMessage
}

func parseStored(raw []byte, ref library.Ref) (stored, error) {
	var s stored
	var more struct {
		Lexical   string          `json:"lexical"`
		UpdatedAt json.RawMessage `json:"updated_at"`
	}
	if err := errors.Join(json.Unmarshal(raw, &s.item), json.Unmarshal(raw, &more)); err != nil {
		return stored{}, fmt.Errorf("parse the document: %w", err)
	}
	if s.ID != ref.ID || s.UpdatedAt.IsZero() {
		return stored{}, errors.New("the answer is not the document that was asked for")
	}
	s.Lexical, s.updated = more.Lexical, more.UpdatedAt
	return s, nil
}

// slot is where the alt text of one use is stored: the bytes of Lexical to replace. from and
// to are equal where there is no alt key yet. The feature image has its own field instead.
// For an image in a card, card is the string that holds the card, and in says where in it.
type slot struct {
	from, to int
	missing  bool
	card     *value
	kind     string
	in       cardImage
}

// editable returns the uses whose alt text can be changed, and for each where it is stored.
func (s stored) editable(cards bool) (uses, []slot, error) {
	var found uses
	var slots []slot
	add := func(src, alt string, role library.Role, at slot) {
		n := len(found)
		found.add(src, alt, "", role)
		if len(found) > n {
			slots = append(slots, at)
		}
	}
	add(s.FeatureImage, s.FeatureImageAlt, library.RoleFeature, slot{})
	if s.Lexical != "" {
		tree, err := parseTree([]byte(s.Lexical))
		if err != nil {
			return nil, nil, fmt.Errorf("parse post lexical: %w", err)
		}
		root := tree.field("root")
		if root == nil || root.fields == nil {
			return nil, nil, errors.New("parse post lexical: no root node")
		}
		image := func(n *value) {
			src, alt := n.field("src"), n.field("alt")
			switch {
			case src == nil:
			case alt == nil:
				add(src.str, "", library.RoleContent, slot{from: src.to, to: src.to, missing: true})
			case alt.isString || alt.null:
				add(src.str, alt.str, library.RoleContent, slot{from: alt.from, to: alt.to})
			}
		}
		// The same nodes as in imagesInLexical; the other cards have no alt text to set.
		// An image in a card counts only if the page shows it the same way.
		var shown []library.ImageUse
		if cards {
			shown = s.document("").Images
		}
		card := func(n *value, kind string) error {
			held := n.field(kind)
			if held == nil || !held.isString {
				return nil
			}
			images, err := editableInCard(kind, held.str)
			if err != nil {
				return err
			}
			for _, in := range images {
				use := uses{in.use}
				use.resolve(s.URL)
				if slices.ContainsFunc(shown, func(u library.ImageUse) bool {
					return u.URL == use[0].URL && u.Role == use[0].Role && u.Alt == use[0].Alt
				}) {
					add(in.use.URL, in.use.Alt, in.use.Role, slot{card: held, kind: kind, in: in})
				}
			}
			return nil
		}
		var failed error
		var walk func(*value)
		walk = func(n *value) {
			kind := n.field("type")
			if cards && kind != nil && (kind.str == "html" || kind.str == "markdown") {
				failed = errors.Join(failed, card(n, kind.str))
			}
			if kind != nil && (kind.str == "image" || kind.str == "gallery") {
				if kind.str == "image" {
					image(n)
				}
				for _, img := range n.field("images").list() {
					image(img)
				}
			}
			for _, c := range n.field("children").list() {
				walk(c)
			}
		}
		walk(root)
		if failed != nil {
			return nil, nil, failed
		}
	}
	found.resolve(s.URL)
	return found, slots, nil
}

// changes returns the fields to send for the edits. Every edit must match a use.
func changes(raw []byte, ref library.Ref, edits []change.Edit, cards bool) (map[string]any, error) {
	if len(edits) == 0 {
		return nil, errors.New("nothing to change")
	}
	s, err := parseStored(raw, ref)
	if err != nil {
		return nil, err
	}
	found, slots, err := s.editable(cards)
	if err != nil {
		return nil, err
	}
	fields := map[string]any{"updated_at": s.updated}
	type patch struct {
		slot
		text []byte
	}
	var patches []patch
	inCards := map[*value]*cardChange{}
	kinds := map[*value]string{}
	used := make([]bool, len(edits))
	for i, use := range found {
		var text *string
		for j, e := range edits {
			if e.Image != use.URL || e.Role != use.Role || e.Old != use.Alt {
				continue
			}
			if text != nil && *text != e.New {
				return nil, fmt.Errorf("two different texts for %s", library.FileName(use.URL))
			}
			text, used[j] = &e.New, true
		}
		switch {
		case text == nil:
		case use.Role == library.RoleFeature:
			fields["feature_image_alt"] = *text
		case slots[i].card != nil:
			at := slots[i]
			c := inCards[at.card]
			if c == nil {
				c = &cardChange{want: map[int]string{}}
				inCards[at.card], kinds[at.card] = c, at.kind
			}
			in := at.in.spot
			if in.markdown && !plainInMarkdown(*text) {
				return nil, errMarkdown
			}
			in.text = in.encode(*text)
			c.spots = append(c.spots, in)
			c.want[at.in.n] = *text
		default:
			quoted, err := quote(*text)
			if err != nil {
				return nil, err
			}
			if slots[i].missing {
				quoted = append([]byte(`,"alt":`), quoted...)
			}
			patches = append(patches, patch{slots[i], quoted})
		}
	}
	if j := slices.Index(used, false); j >= 0 {
		return nil, fmt.Errorf("%s has no such alt text to change", library.FileName(edits[j].Image))
	}
	for held, c := range inCards {
		token, err := rewriteCard(kinds[held], []byte(s.Lexical[held.from:held.to]), held.str, *c)
		if err != nil {
			return nil, err
		}
		patches = append(patches, patch{slot{from: held.from, to: held.to}, token})
	}
	if len(patches) > 0 {
		// From the end, so that the earlier positions stay right.
		slices.SortFunc(patches, func(a, b patch) int { return cmp.Compare(b.from, a.from) })
		lexical := []byte(s.Lexical)
		for _, p := range patches {
			lexical = slices.Replace(lexical, p.from, p.to, p.text...)
		}
		fields["lexical"] = string(lexical)
	}
	return fields, nil
}

// quote returns s as a JSON string, leaving <, > and & as they are.
func quote(s string) ([]byte, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(s); err != nil {
		return nil, fmt.Errorf("encode the text: %w", err)
	}
	return bytes.TrimSuffix(b.Bytes(), []byte("\n")), nil
}

// value is a JSON value and the bytes it came from, so that one can be replaced without
// writing the rest anew.
type value struct {
	from, to       int
	str            string
	isString, null bool
	fields         map[string]*value
	items          []*value
}

func (v *value) field(name string) *value {
	if v == nil {
		return nil
	}
	return v.fields[name]
}

func (v *value) list() []*value {
	if v == nil {
		return nil
	}
	return v.items
}

func parseTree(src []byte) (*value, error) {
	// Valid also limits how deep the value goes, and so how deep parseValue recurses.
	if !json.Valid(src) {
		return nil, errors.New("not valid JSON, or nested too deeply")
	}
	dec := json.NewDecoder(bytes.NewReader(src))
	dec.UseNumber()
	return parseValue(dec, src)
}

func parseValue(dec *json.Decoder, src []byte) (*value, error) {
	// The offset is at the end of the token before; separators lie between it and the value.
	from := int(dec.InputOffset())
	from = len(src) - len(bytes.TrimLeft(src[from:], " \t\r\n,:"))
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	v := &value{from: from}
	switch t := tok.(type) {
	case nil:
		v.null = true
	case string:
		v.str, v.isString = t, true
	case json.Delim:
		if t == '{' {
			v.fields = map[string]*value{}
		}
		for dec.More() {
			var name string
			if v.fields != nil {
				key, err := dec.Token()
				if err != nil {
					return nil, err
				}
				name, _ = key.(string)
			}
			child, err := parseValue(dec, src)
			if err != nil {
				return nil, err
			}
			if v.fields != nil {
				v.fields[name] = child // as in encoding/json, the last of a repeated key counts
			} else {
				v.items = append(v.items, child)
			}
		}
		if _, err := dec.Token(); err != nil {
			return nil, err
		}
	}
	v.to = int(dec.InputOffset())
	return v, nil
}
