package webcheck

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/kevin-burns/ghost-images/internal/audit"
	"github.com/kevin-burns/ghost-images/internal/suggest"
)

// readTimeout is for a whole file, which can be a photo straight from a camera.
const readTimeout = 2 * time.Minute

// Size implements audit.Files.
func (c *Checker) Size(ctx context.Context, address string) (int64, error) {
	size := int64(-1)
	state, _ := c.ask(ctx, http.MethodHead, address, timeout, func(res *http.Response) error {
		size = res.ContentLength
		return nil
	})
	if state == audit.Loads && size >= 0 {
		return size, nil
	}
	return size, asError(c.ask(ctx, http.MethodGet, address, readTimeout, func(res *http.Response) (err error) {
		if size = res.ContentLength; size < 0 {
			size, err = io.Copy(io.Discard, res.Body)
		}
		return err
	}))
}

// Digest implements audit.Files.
func (c *Checker) Digest(ctx context.Context, address string) (string, error) {
	hash := sha256.New()
	err := asError(c.ask(ctx, http.MethodGet, address, readTimeout, func(res *http.Response) error {
		_, err := io.Copy(hash, res.Body)
		return err
	}))
	if err != nil {
		return "", err
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

// maxImage is Mistral's limit, and far more than an image that Ghost has processed.
const maxImage = 20_000_000

// Read implements suggest.Files. It returns only kinds of image that models can look at.
func (c *Checker) Read(ctx context.Context, address string) (suggest.Image, error) {
	var data []byte
	err := asError(c.ask(ctx, http.MethodGet, address, readTimeout, func(res *http.Response) (err error) {
		data, err = io.ReadAll(io.LimitReader(res.Body, maxImage+1))
		return err
	}))
	if err != nil {
		return suggest.Image{}, err
	}
	if len(data) > maxImage {
		return suggest.Image{}, errors.New("the file is larger than 20 MB")
	}
	switch kind := http.DetectContentType(data); kind {
	case "image/jpeg", "image/png", "image/webp", "image/gif":
		return suggest.Image{Type: kind, Data: data}, nil
	}
	return suggest.Image{}, errors.New("only JPEG, PNG, WebP and GIF images can be described")
}

func asError(state audit.State, detail string) error {
	switch state {
	case audit.Loads:
		return nil
	case audit.NoAnswer, audit.NoSuchServer:
		return fmt.Errorf("%w: %s", audit.ErrNoAnswer, detail)
	case audit.Gone, audit.Unclear:
	}
	return errors.New(detail)
}
