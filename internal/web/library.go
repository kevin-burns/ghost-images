package web

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/kevin-burns/ghost-images/internal/audit"
	"github.com/kevin-burns/ghost-images/internal/library"
	"github.com/kevin-burns/ghost-images/internal/suggest"
)

// frame is one image on the contact sheet.
type frame struct {
	Number, Link string
	Picture      picture
	Uses         int
	// Mark says what is wrong with an alt text of the image.
	Mark       string
	Decorative bool
}

type chip struct {
	Name, Link string
	Current    bool
}

type libraryData struct {
	Images, Documents int
	Coverage          library.Coverage
	Query, Filter     string
	Chips             []chip
	Frames            paged[frame]
	// Unproven is set when it cannot be told which images are unused.
	Unproven bool
}

// filters of the library, in the order they are shown.
var filters = []struct{ value, name string }{
	{"", "All"}, {"attention", "Needs attention"}, {"unused", "Unused"}, {"decorative", "Decorative"},
}

func mark(p audit.Problem) string {
	switch p {
	case audit.Missing:
		return "No alt"
	case audit.FileName:
		return "Alt is filename"
	case audit.SameAsCaption:
		return "Repeats caption"
	case audit.Placeholder:
		return "Says nothing"
	}
	return string(p)
}

// marks gives each image that has an alt-text problem its mark. A missing text counts most.
func marks(report audit.AltTextReport) map[string]string {
	out := map[string]string{}
	for _, f := range report.Findings {
		if u := f.Placement.Use.URL; out[u] == "" || f.Problem == audit.Missing {
			out[u] = mark(f.Problem)
		}
	}
	return out
}

// altTexts gives each image the first alt text it has anywhere.
func altTexts(uses []library.Placement) map[string]string {
	out := map[string]string{}
	for _, p := range uses {
		if u := p.Use.URL; out[u] == "" {
			out[u] = p.Use.Alt
		}
	}
	return out
}

func (s *Server) libraryPage(r *http.Request) (answer, error) {
	idx, cov, err := s.library(r)
	if err != nil {
		return answer{}, err
	}
	ctx := r.Context()
	data := libraryData{Coverage: cov, Documents: cov.Documents, Query: r.URL.Query().Get("q"), Filter: r.URL.Query().Get("filter")}
	all, err := idx.Images(ctx)
	if err != nil {
		return answer{}, err
	}
	data.Images = len(all)
	found := all
	if strings.TrimSpace(data.Query) != "" {
		if found, err = idx.Search(ctx, data.Query); err != nil {
			return answer{}, err
		}
	}
	uses, err := idx.AllUses(ctx)
	if err != nil {
		return answer{}, err
	}
	marked := marks(audit.AltText(uses, all))

	attention := 0
	var chosen []library.Image
	data.Unproven = data.Filter == "unused" && !cov.ProvesUnused()
	for _, i := range found {
		if marked[i.URL] != "" {
			attention++
		}
		switch data.Filter {
		case "attention":
			if marked[i.URL] == "" {
				continue
			}
		case "unused":
			if data.Unproven || i.Uses != 0 {
				continue
			}
		case "decorative":
			if !i.Decorative {
				continue
			}
		}
		chosen = append(chosen, i)
	}
	for _, f := range filters {
		q := url.Values{}
		if data.Query != "" {
			q.Set("q", data.Query)
		}
		if f.value != "" {
			q.Set("filter", f.value)
		}
		name := f.name
		if f.value == "attention" {
			name = fmt.Sprintf("%s (%d)", name, attention)
		}
		data.Chips = append(data.Chips, chip{name, (&url.URL{Path: "/", RawQuery: q.Encode()}).String(), data.Filter == f.value})
	}

	page := paginate(r, "page", chosen)
	alts := altTexts(uses)
	frames := paged[frame]{First: page.First, Total: page.Total, Number: page.Number, Last: page.Last, Previous: page.Previous, Next: page.Next}
	for n, i := range page.Items {
		frames.Items = append(frames.Items, frame{
			Number: fmt.Sprintf("%02dA", page.First+n), Link: imagePath(i.URL, r.URL.Query()),
			Picture: s.picture(i.URL, alts[i.URL], true), Uses: i.Uses, Mark: marked[i.URL], Decorative: i.Decorative,
		})
	}
	data.Frames = frames
	return show("library", "Library", "library", data), nil
}

// use is one place an image is used, as the pages show it.
type use struct {
	Place library.Placement
	// Problem is what is wrong with the alt text there.
	Problem string
}

type suggestion struct {
	suggest.Item
	Link string
}

// usedAs tells two uses apart: one post can have an image twice, with different texts.
type usedAs struct {
	place        suggest.Place
	alt, caption string
}

func useOf(p library.Placement) usedAs { return usedAs{suggest.PlaceOf(p), p.Use.Alt, p.Use.Caption} }

type imageData struct {
	// Back is the library as it was left, and Kept what of it the forms of the page keep.
	Back        string
	Kept        map[string]string
	Image       library.Image
	Picture     picture
	Uses        []use
	Suggestions []suggestion
}

// findImage returns the image that wanted means: an address, or a file name that fits one.
func findImage(ctx context.Context, idx Index, wanted string) (library.Image, error) {
	all, err := idx.Images(ctx)
	if err != nil {
		return library.Image{}, err
	}
	found := library.Find(all, wanted)
	for _, i := range found {
		if i.URL == wanted {
			return i, nil
		}
	}
	if len(found) != 1 {
		return library.Image{}, notFound("There is no such image in the index.")
	}
	return found[0], nil
}

func (s *Server) imagePage(r *http.Request) (answer, error) {
	idx, _, err := s.library(r)
	if err != nil {
		return answer{}, err
	}
	ctx := r.Context()
	image, err := findImage(ctx, idx, r.URL.Query().Get("i"))
	if err != nil {
		return answer{}, err
	}
	report, err := audit.AltTextIn(ctx, idx)
	if err != nil {
		return answer{}, err
	}
	places, err := idx.WhereUsed(ctx, image.URL)
	if err != nil {
		return answer{}, err
	}
	data := imageData{Image: image, Picture: s.picture(image.URL, altTexts(places)[image.URL], false)}
	from := fromLibrary(r.URL.Query())
	data.Back, data.Kept = (&url.URL{Path: "/", RawQuery: from.Encode()}).String(), map[string]string{}
	for name := range from {
		data.Kept[name] = from.Get(name)
	}
	problems := map[usedAs]audit.Problem{}
	for _, f := range report.Findings {
		if f.Placement.Use.URL == image.URL {
			problems[useOf(f.Placement)] = f.Problem
		}
	}
	for _, p := range places {
		u := use{Place: p}
		if problem, ok := problems[useOf(p)]; ok && p.Use.Role.HasAltText() {
			u.Problem = mark(problem)
		}
		data.Uses = append(data.Uses, u)
	}
	items, err := suggest.List(ctx, idx, report.Findings)
	if err != nil {
		return answer{}, err
	}
	for _, i := range items {
		if i.Image == image.URL {
			data.Suggestions = append(data.Suggestions, suggestion{i, reviewPath(i.ID)})
		}
	}
	return show("image", data.Picture.Name, "library", data), nil
}

func (s *Server) markDecorative(r *http.Request) (answer, error) {
	idx, _, err := s.library(r)
	if err != nil {
		return answer{}, err
	}
	image, err := findImage(r.Context(), idx, r.PostForm.Get("i"))
	if err != nil {
		return answer{}, err
	}
	if err := idx.SetDecorative(r.Context(), image.URL, r.PostForm.Get("on") == "1"); err != nil {
		return answer{}, err
	}
	return goTo(imagePath(image.URL, r.PostForm)), nil
}
