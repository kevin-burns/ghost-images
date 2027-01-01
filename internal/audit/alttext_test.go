package audit

import (
	"context"
	"errors"
	"testing"

	"github.com/kevin-burns/ghost-images/internal/library"
)

func TestAltText(t *testing.T) {
	const url = "https://blog.example/content/images/2026/10/"
	for _, tt := range []struct {
		name, file, alt, caption string
		want                     Problem
	}{
		{"nothing", "harbour.jpg", "", "", Missing},
		{"nothing, with a caption", "harbour.jpg", "", "Before the ferry", Missing},

		{"the file name", "harbour-dawn.jpg", "harbour-dawn.jpg", "", FileName},
		{"without its extension", "harbour-dawn.jpg", "harbour-dawn", "", FileName},
		{"in other letters", "Harbour_Dawn.jpg", "harbour-dawn", "", FileName},
		{"before Ghost added a number", "harbour-dawn-2.jpg", "harbour-dawn", "", FileName},
		{"another file's name", "a.webp", "IMG_4032.JPG", "", FileName},
		{"a camera's name", "a.webp", "DSC01234", "", FileName},
		{"a phone's name", "a.webp", "PXL_20261012_083000123", "", FileName},
		{"a screenshot's name", "a.png", "Screenshot 2026-11-02 at 10.15.32", "", FileName},
		{"an escaped address", "sp%20ace-x.jpg", "sp ace-x.jpg", "", FileName},

		{"the caption", "a.jpg", "Before the ferry", "Before the ferry", SameAsCaption},
		{"the caption, nearly", "a.jpg", "before the ferry.", "Before the ferry", SameAsCaption},

		{"a word that says nothing", "a.jpg", "image", "", Placeholder},
		{"with punctuation", "a.jpg", "Image.", "", Placeholder},
		{"two words", "a.jpg", "Feature image", "", Placeholder},
		{"with a number", "a.jpg", "Photo 3", "", Placeholder},
		{"only punctuation", "a.jpg", "...", "", Placeholder},

		// Descriptions, however short, are left alone.
		{"short", "beam-100k-qa-v090.png", "BEAM 100k score baseline", "", ""},
		{"starts with image", "a.webp", "Abstract Image illustrating the skills boundaries", "", ""},
		{"the file name as words", "harbour-dawn.jpg", "Harbour dawn", "", ""},
		{"a screenshot of something", "a.png", "Screenshot of the billing page", "", ""},
		{"ends with a file name", "a.png", "An editor with two tabs open on main.png", "", ""},
		{"another script", "a.jpg", "港の夜明け", "", ""},
		{"differs from the caption", "a.jpg", "Boats at sunrise", "Before the ferry", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			p := library.Placement{Use: library.ImageUse{URL: url + tt.file, Alt: tt.alt, Caption: tt.caption, Role: library.RoleContent}}
			r := AltText([]library.Placement{p}, nil)
			if r.Checked != 1 {
				t.Errorf("checked %d", r.Checked)
			}
			switch {
			case tt.want == "" && len(r.Findings) != 0:
				t.Errorf("a good alt text is reported as %q", r.Findings[0].Problem)
			case tt.want != "" && (len(r.Findings) != 1 || r.Findings[0].Problem != tt.want || r.Findings[0].Placement.Use != p.Use):
				t.Errorf("got %+v, want %q", r.Findings, tt.want)
			}
		})
	}
}

// Nobody can set the alt text of these, so they are neither checked nor counted.
func TestAltTextLeavesOutWhatAnAuthorCannotSet(t *testing.T) {
	var all []library.Placement
	for _, role := range []library.Role{library.RoleCard, library.RoleLinkPreview, library.RoleOpenGraph, library.RoleTwitter, library.RoleFeature} {
		all = append(all, library.Placement{Use: library.ImageUse{URL: "a.jpg", Role: role}})
	}
	r := AltText(all, nil)
	if r.Checked != 1 || len(r.Findings) != 1 || r.Findings[0].Placement.Use.Role != library.RoleFeature {
		t.Errorf("got %+v, want only the feature image", r)
	}
}

// Decoration needs no description. It must still not carry a text that a screen reader reads.
func TestAltTextOfDecoration(t *testing.T) {
	r := AltText([]library.Placement{
		at("1", "https://b/line.png", library.RoleContent),
		at("2", "https://b/line.png", library.RoleFeature),
		at("2", "https://b/other.png", library.RoleContent),
		{Use: library.ImageUse{URL: "https://b/line.png", Alt: "line.png", Role: library.RoleContent}},
	}, []library.Image{{URL: "https://b/line.png", Decorative: true}, {URL: "https://b/other.png"}})
	if r.Checked != 4 || r.Decorative != 2 || len(r.Findings) != 2 || r.Findings[0].Placement.Use.URL != "https://b/other.png" || r.Findings[1].Problem != FileName {
		t.Errorf("got %+v", r)
	}
}

type index struct {
	uses   []library.Placement
	images []library.Image
	err    error
}

func (i index) AllUses(context.Context) ([]library.Placement, error) { return i.uses, i.err }
func (i index) Images(context.Context) ([]library.Image, error)      { return i.images, nil }

func TestAltTextIn(t *testing.T) {
	x := index{
		uses:   []library.Placement{{Use: library.ImageUse{URL: "a", Role: library.RoleContent}}, {Use: library.ImageUse{URL: "b", Role: library.RoleContent}}},
		images: []library.Image{{URL: "b", Decorative: true}},
	}
	got, err := AltTextIn(t.Context(), x)
	if err != nil || got.Checked != 2 || len(got.Findings) != 1 || got.Decorative != 1 {
		t.Errorf("got %+v, %v", got, err)
	}
	x.err = errors.New("no index")
	if _, err := AltTextIn(t.Context(), x); !errors.Is(err, x.err) {
		t.Errorf("got %v", err)
	}
}
