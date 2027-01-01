package ghost

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strings"
)

// numbered splits the number that Ghost adds to a name already taken: photo-2 is photo and -2.
var numbered = regexp.MustCompile(`^(.+?)(-\d+)$`)

// uploads is the part of an address that every image stored by Ghost has.
const uploads = "/content/images/"

// StorageOf returns the part of an upload's address that names the storage it is in, or "" if
// Ghost does not store the image. It is the site's own address, or on Ghost(Pro) a folder on a
// server that many sites share.
func StorageOf(imageURL string) string {
	storage, _, ok := strings.Cut(imageURL, uploads)
	if !ok {
		return ""
	}
	return storage
}

// Original implements library.Source. Ghost processes an upload before it stores it under its
// own name: at most 2000 pixels wide, JPEG at 80% quality, metadata removed. It keeps the
// untouched file beside it with _o added to the name (docs.ghost.org/config, "Image
// optimization"). The API does not mention that file, so the only way to know is to ask for it.
//
// Images are public, so no key is sent: an image can be on another server than the site.
func (c *Client) Original(ctx context.Context, imageURL string) (string, error) {
	u, err := url.Parse(imageURL)
	if err != nil || !strings.Contains(u.Path, uploads) {
		return imageURL, nil // not stored by Ghost
	}
	dir, file := path.Split(u.Path)
	ext := path.Ext(file)
	name := strings.TrimSuffix(file, ext)
	candidates := []string{name + "_o" + ext}
	if m := numbered.FindStringSubmatch(name); m != nil {
		candidates = append(candidates, m[1]+"_o"+m[2]+ext) // as older versions of Ghost did
	}
	for _, candidate := range candidates {
		try := *u
		try.Path, try.RawPath, try.RawQuery, try.Fragment = dir+candidate, "", "", ""
		exists, err := c.imageExists(ctx, try.String())
		if err != nil {
			return "", err
		}
		if exists {
			return try.String(), nil
		}
	}
	return imageURL, nil
}

func (c *Client) imageExists(ctx context.Context, imageURL string) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, imageTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, imageURL, nil)
	if err != nil {
		return false, errors.New("the image address cannot be used in a request")
	}
	req.Header.Set("User-Agent", "ghost-images")
	res, err := c.http.Do(req)
	if err != nil {
		return false, fmt.Errorf("look for the original image: %w", err)
	}
	defer func() { _ = res.Body.Close() }()
	switch res.StatusCode {
	case http.StatusOK:
		// Some servers answer a missing file with a page.
		return strings.HasPrefix(res.Header.Get("Content-Type"), "image/"), nil
	case http.StatusNotFound, http.StatusGone:
		return false, nil
	}
	return false, fmt.Errorf("look for the original image: the server answered %d", res.StatusCode)
}
