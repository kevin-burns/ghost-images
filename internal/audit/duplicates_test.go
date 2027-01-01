package audit

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/kevin-burns/ghost-images/internal/library"
)

// files maps an address to its content. An address that is missing cannot be read.
type files struct {
	content map[string]string
	err     error
	mu      sync.Mutex
	sized   int
	read    []string
}

func (f *files) get(u string) (string, error) {
	c, ok := f.content[u]
	if ok {
		return c, nil
	}
	return "", f.err
}

func (f *files) Size(_ context.Context, u string) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sized++
	c, err := f.get(u)
	return int64(len(c)), err
}

func (f *files) Digest(_ context.Context, u string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.read = append(f.read, u)
	c, err := f.get(u)
	return "digest of " + c, err
}

func names(groups [][]library.Image) []string {
	var out []string
	for _, g := range groups {
		var n []string
		for _, i := range g {
			n = append(n, strings.TrimPrefix(i.URL, "https://b/"))
		}
		out = append(out, strings.Join(n, " "))
	}
	return out
}

func TestDuplicates(t *testing.T) {
	for _, tt := range []struct {
		name               string
		content            map[string]string // by file name
		sameFile, sameName []string
	}{
		{"uploaded twice", map[string]string{"a.jpg": "one", "a-1.jpg": "one", "b.jpg": "three"}, []string{"a-1.jpg a.jpg"}, nil},
		{"the same file under two names", map[string]string{"a.jpg": "one", "z.png": "one"}, []string{"a.jpg z.png"}, nil},
		{"the same size is not enough", map[string]string{"a.jpg": "one", "b.jpg": "two"}, nil, nil},
		{"the same name in two months", map[string]string{"10/a.jpg": "one", "11/A.jpg": "other"}, nil, []string{"10/a.jpg 11/A.jpg"}},
		{"a number Ghost may have added", map[string]string{"a.jpg": "one", "a-2.jpg": "other"}, nil, []string{"a-2.jpg a.jpg"}},
		{"a number in a series", map[string]string{"step-1.jpg": "one", "step-2.jpg": "other"}, nil, nil},
		{"a name that says nothing", map[string]string{"image.png": "one", "image-1.png": "other"}, nil, nil},
		{"another type", map[string]string{"a.jpg": "one", "a.png": "other"}, nil, nil},
		{"two files in four uploads", map[string]string{"a.jpg": "one", "a-1.jpg": "one", "a-2.jpg": "other", "a-2-1.jpg": "other"},
			[]string{"a-1.jpg a.jpg", "a-2-1.jpg a-2.jpg"}, []string{"a-1.jpg a-2-1.jpg a-2.jpg a.jpg"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := &files{content: map[string]string{}}
			var images []library.Image
			for n, c := range tt.content {
				f.content["https://b/"+n] = c
				images = append(images, library.Image{URL: "https://b/" + n})
			}
			r, err := Duplicates(t.Context(), f, images, nil)
			if err != nil || r.Checked != len(images) || len(r.Unknown) != 0 {
				t.Fatalf("got %+v, %v", r, err)
			}
			if got := names(r.SameFile); !reflect.DeepEqual(got, tt.sameFile) {
				t.Errorf("same file: got %q, want %q", got, tt.sameFile)
			}
			if got := names(r.SameName); !reflect.DeepEqual(got, tt.sameName) {
				t.Errorf("same name: got %q, want %q", got, tt.sameName)
			}
		})
	}
}

// The file a post uses has been processed by Ghost, so two uploads are compared by original.
func TestDuplicatesComparesOriginalsAndReadsFew(t *testing.T) {
	f := &files{content: map[string]string{"https://b/a_o.jpg": "one", "https://b/c_o.jpg": "one", "https://b/big_o.jpg": "a large file"}}
	r, err := Duplicates(t.Context(), f, []library.Image{
		{URL: "https://b/a.jpg", Original: "https://b/a_o.jpg"}, {URL: "https://b/c.jpg", Original: "https://b/c_o.jpg"}, {URL: "https://b/big.jpg", Original: "https://b/big_o.jpg"},
	}, nil)
	if err != nil || len(r.SameFile) != 1 || len(f.read) != 2 {
		t.Errorf("got %+v, %v; read %v, want only the two of one size", r, err, f.read)
	}
}

func TestDuplicatesLeavesOutLinkPreviews(t *testing.T) {
	f := &files{content: map[string]string{"https://b/i.png": "one", "https://b/i-1.png": "one", "https://b/both.png": "one", "https://b/unused.png": "one"}}
	r, err := Duplicates(t.Context(), f, []library.Image{{URL: "https://b/i.png"}, {URL: "https://b/i-1.png"}, {URL: "https://b/both.png"}, {URL: "https://b/unused.png"}},
		[]library.Placement{at("1", "https://b/i.png", library.RoleLinkPreview), at("1", "https://b/i-1.png", library.RoleLinkPreview),
			at("1", "https://b/both.png", library.RoleLinkPreview), at("2", "https://b/both.png", library.RoleContent)})
	if got := names(r.SameFile); err != nil || r.Checked != 2 || !reflect.DeepEqual(got, []string{"both.png unused.png"}) {
		t.Errorf("got %+v, %v", r, err)
	}
}

func TestDuplicatesThatCannotBeRead(t *testing.T) {
	// The name still says something when the content cannot be read.
	f := &files{content: map[string]string{"https://b/a.jpg": "one"}, err: errors.New("the server answered 404")}
	r, err := Duplicates(t.Context(), f, []library.Image{{URL: "https://b/a.jpg"}, {URL: "https://b/a-1.jpg"}}, nil)
	if err != nil || len(r.SameFile) != 0 || len(r.SameName) != 1 || len(r.Unknown) != 1 || r.Unknown[0].Detail != "the server answered 404" {
		t.Errorf("got %+v, %v", r, err)
	}

	f = &files{err: fmt.Errorf("%w: timeout", ErrNoAnswer)}
	var many []library.Image
	for i := range 200 {
		many = append(many, library.Image{URL: fmt.Sprintf("https://b/x%dx.jpg", i)})
	}
	r, err = Duplicates(t.Context(), f, many, nil)
	if err != nil || len(r.Unknown) != 200 || f.sized > 20 {
		t.Errorf("unknown %d, asked %d, %v", len(r.Unknown), f.sized, err)
	}

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Duplicates(ctx, f, many, nil); err == nil {
		t.Error("cancelled: want an error, not a report")
	}
}
