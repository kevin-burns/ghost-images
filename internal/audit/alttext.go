// Package audit holds the rules that find images needing attention. They work on what the
// library already knows, or ask about the image files through a port.
package audit

import (
	"context"
	"net/url"
	"path"
	"regexp"
	"strings"
	"unicode"

	"github.com/kevin-burns/ghost-images/internal/library"
)

// Problem is what is wrong with an alt text.
type Problem string

const (
	// Missing is not reported for an image marked as decorative in the library. Ghost has no
	// way to say that an empty alt text is on purpose.
	Missing       Problem = "missing"
	FileName      Problem = "file-name"
	SameAsCaption Problem = "same-as-caption"
	Placeholder   Problem = "placeholder"
)

// Finding is one use of an image whose alt text needs attention.
type Finding struct {
	Placement library.Placement
	Problem   Problem
}

// AltTextReport is the outcome of AltText.
type AltTextReport struct {
	// Checked counts the uses where an author can set the alt text.
	Checked  int
	Findings []Finding
	// Decorative counts the uses without alt text that are right as they are.
	Decorative int
}

// Index is what the alt-text audit of a library reads.
type Index interface {
	AllUses(context.Context) ([]library.Placement, error)
	Images(context.Context) ([]library.Image, error)
}

// AltTextIn is AltText of everything an index knows.
func AltTextIn(ctx context.Context, idx Index) (AltTextReport, error) {
	uses, err := idx.AllUses(ctx)
	if err != nil {
		return AltTextReport{}, err
	}
	images, err := idx.Images(ctx)
	if err != nil {
		return AltTextReport{}, err
	}
	return AltText(uses, images), nil
}

// AltText finds missing and weak alt text, in the order of the uses it is given. It reports
// only texts that are certainly not a description: short is not a problem. The images say which
// of them are decorative.
func AltText(uses []library.Placement, images []library.Image) AltTextReport {
	var r AltTextReport
	decorative := map[string]bool{}
	for _, i := range images {
		decorative[i.URL] = i.Decorative
	}
	for _, p := range uses {
		if !p.Use.Role.HasAltText() {
			continue
		}
		r.Checked++
		problem := altProblem(p.Use)
		if problem == Missing && decorative[p.Use.URL] {
			r.Decorative++
			continue
		}
		if problem != "" {
			r.Findings = append(r.Findings, Finding{p, problem})
		}
	}
	return r
}

func altProblem(u library.ImageUse) Problem {
	switch {
	case u.Alt == "":
		return Missing
	case isFileName(u.Alt, u.URL):
		return FileName
	case saysNothing(u.Alt):
		return Placeholder
	case u.Caption != "" && letters(u.Alt) == letters(u.Caption):
		return SameAsCaption
	}
	return ""
}

var (
	imageExt = regexp.MustCompile(`(?i)\.(jpe?g|png|gif|webp|avif|svg|heic|tiff?|bmp)$`)
	// counter is the number Ghost adds to a name already taken.
	counter = regexp.MustCompile(`-\d+$`)
	// deviceName is what cameras, phones and screenshot tools call a file.
	deviceName = regexp.MustCompile(`(?i)^((img|dsc|dscn|dscf|pxl|mvimg|gopr|dji)[ _-]?\d{3,}[\w-]*|screen ?shot[ _-]*\d[\d .:_-]*(at)?[\d .:_-]*([ap]m)?)$`)
)

func isFileName(alt, imageURL string) bool {
	stem := imageExt.ReplaceAllString(alt, "")
	if deviceName.MatchString(stem) {
		return true
	}
	oneWord := !strings.ContainsFunc(alt, unicode.IsSpace)
	if hasExt := stem != alt; hasExt && oneWord {
		return true
	} else if !hasExt && !oneWord {
		return false // the file name written as words is a description
	}
	file := imageURL
	if u, err := url.Parse(imageURL); err == nil {
		file = u.Path
	}
	file = strings.TrimSuffix(path.Base(file), path.Ext(file))
	return letters(stem) != "" && (letters(stem) == letters(file) || letters(stem) == letters(counter.ReplaceAllString(file, "")))
}

// emptyWords say only that there is an image.
var emptyWords = map[string]bool{
	"image": true, "img": true, "photo": true, "photograph": true, "picture": true, "pic": true,
	"graphic": true, "illustration": true, "screenshot": true, "figure": true, "banner": true,
	"cover": true, "hero": true, "thumbnail": true, "feature image": true, "featured image": true,
	"cover image": true, "hero image": true, "header image": true, "blog image": true,
	"alt": true, "alt text": true, "description": true, "image description": true,
	"placeholder": true, "untitled": true, "todo": true, "tbd": true, "test": true, "none": true,
}

func saysNothing(alt string) bool {
	words := strings.FieldsFunc(strings.ToLower(alt), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsMark(r) })
	return len(words) == 0 || emptyWords[strings.Join(words, " ")]
}

// letters reduces a text to its letters and digits, for comparing.
func letters(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.IsMark(r) {
			return unicode.ToLower(r)
		}
		return -1
	}, s)
}
