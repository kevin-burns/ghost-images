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
