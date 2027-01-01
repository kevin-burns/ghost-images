package audit

import "github.com/kevin-burns/ghost-images/internal/library"

// CardProblem is what is wrong with a document's social cards.
type CardProblem string

const (
	// NoCardImage means a card has no image of the document's own. Ghost then shows the
	// site-wide one, the same for every such document, or none.
	NoCardImage CardProblem = "no-image"
	// CardsDiffer means one card has its own image and the other falls back to a different
	// one. Each card falls back to the feature image, never to the other card.
	CardsDiffer CardProblem = "cards-differ"
)

// CardFinding is a document whose social cards need attention.
type CardFinding struct {
	Document library.Document
	Problem  CardProblem
	// Facebook and X are the images the cards show, empty for none of the document's own.
	Facebook, X string
}

// CardReport is the outcome of SocialCards.
type CardReport struct {
	Checked  int
	Findings []CardFinding
	// FeatureImage counts documents where both cards show the feature image because neither
	// has its own. That works, so it is not a finding.
	FeatureImage int
}

// SocialCards finds posts and pages that will look wrong when they are shared. Two different images
// that were both set are taken to be on purpose.
func SocialCards(docs []library.Document) CardReport {
	var r CardReport
	for _, d := range docs {
		if !d.Kind.IsArticle() {
			continue
		}
		r.Checked++
		set := map[library.Role]string{}
		for _, u := range d.Images {
			set[u.Role] = u.URL
		}
		feature, og, x := set[library.RoleFeature], set[library.RoleOpenGraph], set[library.RoleTwitter]
		f := CardFinding{Document: d, Facebook: og, X: x}
		if og == "" {
			f.Facebook = feature
		}
		if x == "" {
			f.X = feature
		}
		switch {
		case f.Facebook == "" || f.X == "":
			f.Problem = NoCardImage
		case f.Facebook != f.X && (og == "" || x == ""):
			f.Problem = CardsDiffer
		case og == "" && x == "":
			r.FeatureImage++
			continue
		default:
			continue
		}
		r.Findings = append(r.Findings, f)
	}
	return r
}
