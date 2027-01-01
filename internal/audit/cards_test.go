package audit

import (
	"testing"

	"github.com/kevin-burns/ghost-images/internal/library"
)

func TestSocialCards(t *testing.T) {
	for _, tt := range []struct {
		name                string
		feature, og, x      string
		want                CardProblem
		facebook, xCard     string
		usesFeatureForCards bool
	}{
		{"nothing set", "", "", "", NoCardImage, "", "", false},
		{"only the Facebook image", "", "og", "", NoCardImage, "og", "", false},
		{"only the X image", "", "", "x", NoCardImage, "", "x", false},
		{"the X card falls back to another picture", "f", "og", "", CardsDiffer, "og", "f", false},
		{"the Facebook card falls back to another picture", "f", "", "x", CardsDiffer, "f", "x", false},

		{"the feature image does for both", "f", "", "", "", "f", "f", true},
		{"both set to one picture", "f", "card", "card", "", "card", "card", false},
		{"both set, without a feature image", "", "card", "card", "", "card", "card", false},
		{"two pictures on purpose", "f", "og", "x", "", "og", "x", false},
		{"one set to the feature image", "f", "f", "", "", "f", "f", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			d := library.Document{ID: "1", Kind: library.KindPost, Images: []library.ImageUse{{URL: "in the text", Role: library.RoleContent}}}
			for role, url := range map[library.Role]string{library.RoleFeature: tt.feature, library.RoleOpenGraph: tt.og, library.RoleTwitter: tt.x} {
				if url != "" {
					d.Images = append(d.Images, library.ImageUse{URL: url, Role: role})
				}
			}
			r := SocialCards([]library.Document{d})
			if r.Checked != 1 || (r.FeatureImage == 1) != tt.usesFeatureForCards {
				t.Errorf("got %+v", r)
			}
			if tt.want == "" {
				if len(r.Findings) != 0 {
					t.Errorf("reported as %q", r.Findings[0].Problem)
				}
				return
			}
			if len(r.Findings) != 1 {
				t.Fatalf("got %d findings", len(r.Findings))
			}
			if f := r.Findings[0]; f.Problem != tt.want || f.Facebook != tt.facebook || f.X != tt.xCard || f.Document.ID != "1" {
				t.Errorf("got %+v", f)
			}
		})
	}
}

func TestOnlyArticlesAreCheckedForSocialCards(t *testing.T) {
	var docs []library.Document
	for _, k := range []library.Kind{library.KindPost, library.KindPage, library.KindTag, library.KindAuthor, library.KindNewsletter, library.KindSite} {
		docs = append(docs, library.Document{ID: "1", Kind: k})
	}
	if r := SocialCards(docs); r.Checked != 2 || len(r.Findings) != 2 {
		t.Errorf("got %+v", r)
	}
}
