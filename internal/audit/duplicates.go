package audit

import (
	"cmp"
	"context"
	"errors"
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/kevin-burns/ghost-images/internal/library"
)

// ErrNoAnswer is wrapped by errors from Files when the server could not be reached at all.
var ErrNoAnswer = errors.New("no answer")

// Files reads image files from any server. It must be safe for concurrent use.
type Files interface {
	// Size returns the length of the file in bytes, if possible without reading it.
	Size(ctx context.Context, address string) (int64, error)
	// Digest reads the file and returns a value that only identical files share.
	Digest(ctx context.Context, address string) (string, error)
}

// DuplicateReport is the outcome of Duplicates. Every group has at least two images.
type DuplicateReport struct {
	Checked int
	// SameFile groups images whose files are identical.
	SameFile [][]library.Image
	// SameName groups images that share a name but are not all known to be the same file. It
	// is a hint: they can be two versions of one picture or have nothing in common.
	SameName [][]library.Image
	// Unknown images could not be read, so they are compared by name only.
	Unknown []ImageFinding
}

// Duplicates finds images that were uploaded more than once. It compares original files,
// because what a site makes of two identical uploads need not be identical. Only files of
// equal size are read. Images used for nothing but link previews are left out.
func Duplicates(ctx context.Context, files Files, images []library.Image, uses []library.Placement) (DuplicateReport, error) {
	images = withoutLinkPreviews(images, uses)
	slices.SortFunc(images, func(a, b library.Image) int { return cmp.Compare(a.URL, b.URL) })

	var (
		asked   servers
		sizes   = make([]int64, len(images))
		digests = make([]string, len(images))
		errs    = make([]error, len(images))
	)
	read := func(i int, do func(address string) error) {
		address := cmp.Or(images[i].Original, images[i].URL)
		if asked.dead(address) {
			errs[i] = errors.New(notTried)
			return
		}
		if errs[i] = do(address); errors.Is(errs[i], ErrNoAnswer) {
			asked.gaveNoAnswer(address)
		}
	}
	err := inParallel(ctx, len(images), func(i int) {
		read(i, func(address string) (err error) {
			sizes[i], err = files.Size(ctx, address)
			return err
		})
	})
	if err != nil {
		return DuplicateReport{}, err
	}
	ofSize := map[int64]int{}
	for i, size := range sizes {
		if errs[i] == nil {
			ofSize[size]++
		}
	}
	err = inParallel(ctx, len(images), func(i int) {
		if errs[i] != nil || ofSize[sizes[i]] < 2 {
			return
		}
		read(i, func(address string) (err error) {
			digests[i], err = files.Digest(ctx, address)
			return err
		})
	})
	if err != nil {
		return DuplicateReport{}, err
	}

	r := DuplicateReport{Checked: len(images)}
	for i, e := range errs {
		if e != nil {
			digests[i] = ""
			r.Unknown = append(r.Unknown, ImageFinding{URL: images[i].URL, Detail: e.Error()})
		}
	}
	pick := func(group []int) (out []library.Image) {
		for _, i := range group {
			out = append(out, images[i])
		}
		return out
	}
	for _, group := range groups(digests) {
		r.SameFile = append(r.SameFile, pick(group))
	}
	for _, group := range groups(sharedNames(images)) {
		first := digests[group[0]]
		if first == "" || slices.ContainsFunc(group, func(i int) bool { return digests[i] != first }) {
			r.SameName = append(r.SameName, pick(group))
		}
	}
	return r, nil
}

func withoutLinkPreviews(images []library.Image, uses []library.Placement) []library.Image {
	previewed, chosen := map[string]bool{}, map[string]bool{}
	for _, p := range uses {
		if p.Use.Role == library.RoleLinkPreview {
			previewed[p.Use.URL] = true
		} else {
			chosen[p.Use.URL] = true
		}
	}
	var out []library.Image
	for _, i := range images {
		if chosen[i.URL] || !previewed[i.URL] {
			out = append(out, i)
		}
	}
	return out
}

// groups returns the positions of equal keys, in order of first position. Empty keys equal
// nothing.
func groups(keys []string) [][]int {
	var order []string
	at := map[string][]int{}
	for i, k := range keys {
		if k == "" {
			continue
		}
		if at[k] == nil {
			order = append(order, k)
		}
		at[k] = append(at[k], i)
	}
	var out [][]int
	for _, k := range order {
		if len(at[k]) > 1 {
			out = append(out, at[k])
		}
	}
	return out
}

var numberedName = regexp.MustCompile(`^(.+)-\d+$`)

// sharedNames returns the name to compare each image by, or "" if its name says nothing.
//
// A site adds -1 to a name that is taken, but people number their files too. So the number is
// ignored only if the name without it exists: a.jpg and a-1.jpg share a name, and step-1.jpg
// and step-2.jpg do not.
func sharedNames(images []library.Image) []string {
	names := make([]string, len(images))
	known := map[string]bool{}
	for i, image := range images {
		names[i] = strings.ToLower(library.FileName(image.URL))
		known[names[i]] = true
	}
	for i, name := range names {
		ext := path.Ext(name)
		stem := strings.TrimSuffix(name, ext)
		for {
			m := numberedName.FindStringSubmatch(stem)
			if m == nil || !known[m[1]+ext] {
				break
			}
			stem = m[1]
		}
		words := strings.FieldsFunc(stem, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) && !unicode.IsMark(r) })
		names[i] = stem + ext
		if len(words) == 0 || emptyWords[strings.Join(words, " ")] {
			names[i] = ""
		}
	}
	return names
}
