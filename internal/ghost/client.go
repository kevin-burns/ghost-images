package ghost

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"iter"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/kevin-burns/altsheet/internal/library"
)

const (
	requestTimeout = 30 * time.Second
	imageTimeout   = 10 * time.Second
	pageSize       = 50  // documents with their html
	listSize       = 100 // ids and times; Ghost 6 sends no more than this
	maxResponse    = 64 << 20
)

// Client reads one Ghost site. It has no method that writes; see Editor for that.
type Client struct {
	base string
	key  Key
	http *http.Client
}

// Connect prepares a client for the site at siteURL. It does not contact the site.
func Connect(siteURL string, key Key) (*Client, error) {
	if key.parts == nil {
		return nil, errors.New("no Ghost API key")
	}
	u, err := url.Parse(strings.TrimSpace(siteURL))
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return nil, errors.New("the site address must look like https://example.com")
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, errors.New("the site address must not contain a user name, a query or a fragment")
	}
	if key.isAdmin() && u.Scheme == "http" && !isLoopback(u.Hostname()) {
		return nil, errors.New("an Admin API key needs an https address, or a site on this computer")
	}
	return &Client{
		base: u.Scheme + "://" + u.Host + strings.TrimRight(u.EscapedPath(), "/"),
		key:  key,
		http: &http.Client{
			// A redirect means the address is wrong or a login page is in front of the site.
			// Following it would send the key somewhere the user did not name.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}, nil
}

func isLoopback(host string) bool {
	ip := net.ParseIP(host)
	return host == "localhost" || (ip != nil && ip.IsLoopback())
}

var _ library.Source = (*Client)(nil)

// SeesEverything reports whether a complete read includes all content. With a Content API key
// it does not: Ghost leaves out drafts, and removes blocks hidden from the public without a
// sign of it in the answer. An image must then never be called unused.
func (c *Client) SeesEverything() bool { return c.key.isAdmin() }

// Site returns the address the client was given.
func (c *Client) Site() string { return c.base }

// resource is a part of the API, and the kind of document that is in it.
type resource struct {
	name string
	kind library.Kind
}

// resources are the two kinds of content that hold images. Ghost serves them separately. The
// other places with images are in places.go.
var resources = []resource{{"posts", library.KindPost}, {"pages", library.KindPage}}

// List implements library.Source. It asks only for ids and times, so it is cheap.
func (c *Client) List(ctx context.Context) ([]library.Stamp, error) {
	out := []library.Stamp{{Ref: library.Ref{Kind: library.KindSite, ID: siteID}}}
	for _, r := range append(slices.Clone(resources), c.places()...) {
		for it, err := range c.browse(ctx, r.name, url.Values{"fields": {"id,updated_at"}, "limit": {strconv.Itoa(listSize)}}) {
			if forbidden(err) && !r.kind.IsArticle() {
				out = append(out, library.Stamp{Ref: library.Ref{Kind: r.kind, ID: whole}})
				break
			}
			if err != nil {
				return nil, err
			}
			out = append(out, library.Stamp{Ref: library.Ref{Kind: r.kind, ID: it.ID}, UpdatedAt: it.UpdatedAt})
		}
	}
	return out, nil
}

// Documents implements library.Source. A document deleted since it was listed is left out.
func (c *Client) Documents(ctx context.Context, refs []library.Ref) iter.Seq2[library.Document, error] {
	return func(yield func(library.Document, error) bool) {
		for _, r := range append(slices.Clone(resources), c.places()...) {
			var ids []string
			for _, ref := range refs {
				switch {
				case ref.Kind != r.kind:
				case ref.ID == whole:
					if !yield(library.Document{ID: whole, Kind: r.kind, Title: string(r.kind) + "s", Unread: mayNotRead}, nil) {
						return
					}
				default:
					ids = append(ids, ref.ID)
				}
			}
			for batch := range slices.Chunk(ids, pageSize) {
				q := url.Values{"formats": {"html"}, "limit": {strconv.Itoa(pageSize)}, "filter": {"id:[" + strings.Join(batch, ",") + "]"}}
				if !r.kind.IsArticle() {
					q.Del("formats")
				}
				for it, err := range c.browse(ctx, r.name, q) {
					if err != nil {
						yield(library.Document{}, err)
						return
					}
					d := it.place(r.kind, c.base)
					if r.kind.IsArticle() {
						d = it.document(r.kind)
					}
					if !yield(d, nil) {
						return
					}
				}
			}
		}
		if slices.Contains(refs, library.Ref{Kind: library.KindSite, ID: siteID}) {
			yield(c.site(ctx))
		}
	}
}

// item is a post or page as Ghost sends it, or a tag, author or newsletter, which have a name
// in place of a title. Absent and null fields become empty.
type item struct {
	ID                  string    `json:"id"`
	Title               string    `json:"title"`
	URL                 string    `json:"url"`
	Status              string    `json:"status"`
	UpdatedAt           time.Time `json:"updated_at"`
	HTML                string    `json:"html"`
	FeatureImage        string    `json:"feature_image"`
	FeatureImageAlt     string    `json:"feature_image_alt"`
	FeatureImageCaption string    `json:"feature_image_caption"`
	OGImage             string    `json:"og_image"`
	TwitterImage        string    `json:"twitter_image"`
	Name                string    `json:"name"`
	ProfileImage        string    `json:"profile_image"`
	CoverImage          string    `json:"cover_image"`
	HeaderImage         string    `json:"header_image"`
	// Access is sent only to a Content API key. False means html is empty or cut off at the
	// paywall.
	Access *bool `json:"access"`
}

func (it item) document(kind library.Kind) library.Document {
	d := library.Document{
		ID: it.ID, Kind: kind, Title: it.Title, URL: it.URL, Status: it.Status, UpdatedAt: it.UpdatedAt,
	}
	if it.Access != nil && !*it.Access {
		d.Unread = "for members only; a Content API key cannot read all of it"
	}
	var found uses
	caption, err := plainText(it.FeatureImageCaption)
	if err != nil {
		d.Unread = err.Error()
	}
	found.add(it.FeatureImage, it.FeatureImageAlt, caption, library.RoleFeature)
	found.add(it.OGImage, "", "", library.RoleOpenGraph)
	found.add(it.TwitterImage, "", "", library.RoleTwitter)
	body, err := readHTML(it.HTML)
	if err != nil {
		d.Unread = err.Error()
	}
	for i := range found {
		if found[i].Role == library.RoleFeature {
			found[i].Context.After = body.opening()
		}
	}
	found = append(found, body.uses...)
	found.resolve(it.URL)
	d.Images = found
	return d
}

// browse reads all pages of a query on a resource. Sorting by id keeps the pages stable while it reads,
// and the final count shows whether something was added or removed meanwhile.
//
// With a Content API key, Ghost counts tags that it does not send: one site had 17 and sent 13,
// each time. So for a resource other than posts and pages, fewer than the count is no error with
// such a key. Nothing is called unused then anyway; see SeesEverything.
func (c *Client) browse(ctx context.Context, name string, q url.Values) iter.Seq2[item, error] {
	return func(yield func(item, error) bool) {
		fail := func(err error) { yield(item{}, fmt.Errorf("read %s: %w", name, err)) }
		q.Set("order", "id asc")
		holdsBack := !c.key.isAdmin() && !slices.ContainsFunc(resources, func(r resource) bool { return r.name == name })
		seen, first := 0, 0
		for page := 1; ; page++ {
			q.Set("page", strconv.Itoa(page))
			body, err := c.get(ctx, name, q)
			if err != nil {
				fail(err)
				return
			}
			var part struct {
				Meta struct {
					Pagination *struct {
						Total int  `json:"total"`
						Next  *int `json:"next"`
					} `json:"pagination"`
				} `json:"meta"`
			}
			var items []item
			parts := map[string]json.RawMessage{}
			err = errors.Join(json.Unmarshal(body, &part), json.Unmarshal(body, &parts))
			if err == nil && parts[name] != nil {
				err = json.Unmarshal(parts[name], &items)
			}
			if err != nil {
				fail(fmt.Errorf("the answer is not JSON from Ghost; is a login page or proxy in front of the site? (%w)", err))
				return
			}
			if part.Meta.Pagination == nil {
				fail(errors.New("the answer has no page count, so it may not be from Ghost"))
				return
			}
			for _, it := range items {
				seen++
				if !yield(it, nil) {
					return
				}
			}
			next, total := part.Meta.Pagination.Next, part.Meta.Pagination.Total
			if page == 1 {
				first = total
			}
			if next == nil {
				if seen != total && (!holdsBack || seen > total || total != first) {
					fail(fmt.Errorf("got %d of %d; the site may have changed during the read, so try again", seen, total))
				}
				return
			}
			if *next != page+1 {
				fail(fmt.Errorf("page %d is followed by page %d", page, *next))
				return
			}
		}
	}
}

// get asks for a resource and returns the body of the answer.
func (c *Client) get(ctx context.Context, resource string, q url.Values) ([]byte, error) {
	return c.send(ctx, http.MethodGet, resource, q, nil)
}

// statusError is an answer from the site other than 200 or a redirect.
type statusError struct {
	code int
	msg  string
}

func (e *statusError) Error() string { return fmt.Sprintf("the site answered %d: %s", e.code, e.msg) }

// send sends one request and returns the body of a 200 answer. Its errors never contain the
// key, the token or a URL with a query.
func (c *Client) send(ctx context.Context, method, resource string, q url.Values, data []byte) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()

	api, token := "content", ""
	if c.key.isAdmin() {
		api, token = "admin", c.key.token(time.Now())
	} else {
		q.Set("key", c.key.parts.content)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+"/ghost/api/"+api+"/"+resource+"/?"+q.Encode(), bytes.NewReader(data))
	if err != nil {
		return nil, refused{errors.New("the site address cannot be used in a request")}
	}
	req.Header.Set("Accept-Version", "v5.0")
	req.Header.Set("User-Agent", "altsheet")
	if data != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Ghost "+token)
	}

	res, err := c.http.Do(req)
	if err != nil {
		// url.Error prints the whole URL, and a Content API key is in its query.
		if ue, ok := errors.AsType[*url.Error](err); ok {
			err = ue.Err
		}
		return nil, fmt.Errorf("connect to the site: %w", err)
	}
	defer func() { _ = res.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(res.Body, maxResponse+1))
	if err != nil {
		return nil, fmt.Errorf("read the answer: %w", err)
	}
	if len(body) > maxResponse {
		return nil, fmt.Errorf("the answer is over %d MB", maxResponse>>20)
	}

	if res.StatusCode >= 300 && res.StatusCode < 400 {
		to := "another address"
		if loc, err := res.Location(); err == nil {
			to = loc.Scheme + "://" + loc.Host
		}
		return nil, fmt.Errorf("the site redirects to %s; use its own address, not one behind a login page", to)
	}
	if res.StatusCode != http.StatusOK {
		return nil, &statusError{res.StatusCode, c.scrub(reason(body), token)}
	}
	return body, nil
}

// reason returns the message from a Ghost error answer.
func reason(body []byte) string {
	var e struct {
		Errors []struct {
			Message string `json:"message"`
		} `json:"errors"`
	}
	if json.Unmarshal(body, &e) != nil || len(e.Errors) == 0 {
		return "no message from Ghost"
	}
	return e.Errors[0].Message
}

func (c *Client) scrub(s, token string) string {
	for _, secret := range []string{c.key.parts.content, token} {
		if secret != "" {
			s = strings.ReplaceAll(s, secret, "[hidden]")
		}
	}
	return s
}
