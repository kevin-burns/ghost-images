// Package webcheck asks any web server about an image: whether it still loads, how large it is
// and what is in it. It knows nothing about Ghost and never holds a key.
package webcheck

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/kevin-burns/ghost-images/internal/audit"
)

const (
	timeout      = 10 * time.Second
	maxRedirects = 10
)

var errRedirects = errors.New("too many redirects")

// Checker implements audit.Checker and audit.Files.
type Checker struct{ http *http.Client }

// New returns a Checker that follows redirects, as a browser does.
func New() *Checker {
	return &Checker{&http.Client{CheckRedirect: func(_ *http.Request, via []*http.Request) error {
		if len(via) >= maxRedirects {
			return errRedirects
		}
		return nil
	}}}
}

// Check implements audit.Checker. HEAD saves downloading the image, but some servers refuse it
// or answer it wrongly, so only GET can show that an image does not load.
func (c *Checker) Check(ctx context.Context, imageURL string) (audit.State, string) {
	u, err := url.Parse(imageURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return audit.Gone, "not a web address"
	}
	state, detail := c.ask(ctx, http.MethodHead, imageURL, timeout, nil)
	if state == audit.Loads || state == audit.NoSuchServer {
		return state, detail
	}
	return c.ask(ctx, http.MethodGet, imageURL, timeout, nil)
}

// ask makes one request. If the image loads and use is set, use gets the answer, and an error
// from it means that the answer broke off.
func (c *Checker) ask(ctx context.Context, method, imageURL string, limit time.Duration, use func(*http.Response) error) (audit.State, string) {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, imageURL, nil)
	if err != nil {
		return audit.Gone, "not a web address"
	}
	req.Header.Set("User-Agent", "ghost-images")
	res, err := c.http.Do(req)
	if err != nil {
		return failure(err)
	}
	defer func() { _ = res.Body.Close() }()
	switch code := res.StatusCode; {
	case code == http.StatusNotFound, code == http.StatusGone:
		return audit.Gone, fmt.Sprintf("the server answered %d", code)
	case code != http.StatusOK:
		return audit.Unclear, fmt.Sprintf("the server answered %d", code)
	case strings.HasPrefix(strings.ToLower(res.Header.Get("Content-Type")), "text/html"):
		return audit.Gone, "the address gives a web page, not an image"
	}
	if use != nil {
		if err := use(res); err != nil {
			return failure(err)
		}
	}
	return audit.Loads, ""
}

func failure(err error) (audit.State, string) {
	if errors.Is(err, errRedirects) {
		return audit.Unclear, errRedirects.Error()
	}
	if dns, ok := errors.AsType[*net.DNSError](err); ok && dns.IsNotFound {
		return audit.NoSuchServer, "there is no server with this name"
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return audit.NoAnswer, "the server did not answer in time"
	}
	if wrapped, ok := errors.AsType[*url.Error](err); ok {
		err = wrapped.Err // without the address, which the report already shows
	}
	return audit.NoAnswer, err.Error()
}
