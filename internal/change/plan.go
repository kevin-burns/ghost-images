package change

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/kevin-burns/altsheet/internal/library"
)

// Wish is an accepted alt text for one use, as the index knows it: the document was last changed
// at Placement.Document.UpdatedAt, and the use had the alt text Placement.Use.Alt.
type Wish struct {
	Placement library.Placement
	Text      string
}

// Left is a use that a plan leaves as it is.
type Left struct {
	Use    library.ImageUse
	Reason string
	// InCard is set if the image is left alone because of an HTML or Markdown card: changing
	// cards was not allowed, or the place of its alt text in the card cannot be told apart.
	InCard bool
	// Why is set for the reasons that the owner can do something about.
	Why Why
}

// Why is a reason to leave a use out that the owner can do away with.
type Why string

const (
	// Weak means that the use has an alt text already, and replacing was not asked for.
	Weak Why = "weak"
	// InCards means that the use is in a card, and changing cards was not allowed.
	InCards Why = "cards"
	// Stale means that the document has changed since the last refresh.
	Stale Why = "stale"
)

// PostPlan is what to do to one post or page.
type PostPlan struct {
	// Post is the document as it was read for the plan. If it is gone, only Document is set, to
	// what was known about it.
	Post  Post
	Edits []Edit
	Left  []Left
	// Undoes is the record that these edits take back, or 0.
	Undoes int64
	// Cards is set if the edits may change cards.
	Cards bool
}

// Plan reads each document once and says what would change. The posts are in the order of the
// wishes. A weak alt text is only replaced if replace is set. A use in a card that stays as it
// is gets a Left of its own, also if other uses of the image are changed.
//
// An edit is found again only by its image, role and text. So that every write can be taken back
// exactly, no edit gives a text that the image has already in that post and role, and no two edits
// give one image the same text. Where that would happen, a missing alt text is filled first.
func Plan(ctx context.Context, r Reader, wishes []Wish, replace bool) ([]PostPlan, error) {
	var refs []library.Ref
	byRef := map[library.Ref][]Wish{}
	for _, w := range wishes {
		ref := w.Placement.Document.Ref()
		if byRef[ref] == nil {
			refs = append(refs, ref)
		}
		byRef[ref] = append(byRef[ref], w)
	}
	var out []PostPlan
	for _, ref := range refs {
		post, err := r.Read(ctx, ref)
		gone := errors.Is(err, ErrGone)
		if err != nil && !gone {
			return nil, fmt.Errorf("read %s %q: %w", ref.Kind, byRef[ref][0].Placement.Document.Title, err)
		}
		p := PostPlan{Post: post, Cards: post.Cards}
		if gone {
			p.Post = Post{Document: byRef[ref][0].Placement.Document}
			p.Post.Images = nil
		}
		// Missing alt texts first. Among equals the order stays.
		todo := slices.Clone(byRef[ref])
		slices.SortStableFunc(todo, func(a, b Wish) int {
			return cmp.Compare(min(len(a.Placement.Use.Alt), 1), min(len(b.Placement.Use.Alt), 1))
		})
		seen := map[Edit]bool{}
		for _, w := range todo {
			u := w.Placement.Use
			e := Edit{Image: u.URL, Role: u.Role, Old: u.Alt, New: w.Text}
			if seen[e] {
				continue
			}
			seen[e] = true
			reason, inCard := "", false
			var why Why
			switch {
			case gone:
				reason = fmt.Sprintf("the %s is no longer on the site", ref.Kind)
			case !post.UpdatedAt.Equal(w.Placement.Document.UpdatedAt):
				reason = fmt.Sprintf("the %s has changed since the last refresh; run refresh first", ref.Kind)
				why = Stale
			case uses(post.Editable, e.Image, e.Role, e.Old) == 0 && uses(post.Images, e.Image, e.Role, e.Old) > 0:
				reason, inCard, why = cardReason(post.Cards), true, cardWhy(post.Cards)
			case uses(post.Editable, e.Image, e.Role, e.Old) == 0:
				reason = "the image no longer has the alt text that it had"
			case e.Old != "" && !replace:
				reason = "the image has a weak alt text already, and replacing was not asked for"
				why = Weak
			case e.New == "":
				reason = "there is no new text"
			case e.New == e.Old:
				reason = "the image has this alt text already"
			default:
				reason = p.take(r, e)
				if reason == "" && uses(post.Images, e.Image, e.Role, e.Old) > uses(post.Editable, e.Image, e.Role, e.Old) {
					p.Left = append(p.Left, Left{u, cardReason(post.Cards), true, cardWhy(post.Cards)})
				}
			}
			if reason != "" {
				p.Left = append(p.Left, Left{u, reason, inCard, why})
			}
		}
		out = append(out, p)
	}
	return out, nil
}

// cardReason says why a use in a card stays as it is.
func cardReason(allowed bool) string {
	if allowed {
		return "the image is in an HTML or Markdown card, and its alt text cannot be told apart safely from the text around it; change it in the editor"
	}
	return "the image is in an HTML or Markdown card, where its alt text is part of your own text"
}

func cardWhy(allowed bool) Why {
	if allowed {
		return ""
	}
	return InCards
}

// take adds an edit that can be written and taken back, or says why not.
func (p *PostPlan) take(r Reader, e Edit) string {
	if err := r.Check(p.Post, e); err != nil {
		return err.Error()
	}
	return p.add(e)
}

const alike = "the image is used more than once here, and after this change its alt texts could not be told apart to take it back; change it in the editor"

// add takes an edit into the plan, or says why not. See Plan for the rule.
func (p *PostPlan) add(e Edit) string {
	for _, have := range p.Edits {
		if have.Image != e.Image || have.Role != e.Role {
			continue
		}
		if have.Old == e.Old {
			return "another text is to be written for the same use"
		}
		if have.New == e.New {
			return alike
		}
	}
	if uses(p.Post.Editable, e.Image, e.Role, e.New) > 0 {
		return alike
	}
	p.Edits = append(p.Edits, e)
	return ""
}

// uses counts the uses of an image in one role with one alt text.
func uses(all []library.ImageUse, image string, role library.Role, alt string) int {
	n := 0
	for _, u := range all {
		if u.URL == image && u.Role == role && u.Alt == alt {
			n++
		}
	}
	return n
}

// PlanUndo says how to take back the write of a record, given all records. The document may have
// been changed since: only alt texts that are still the ones that were written are put back.
// Edits that have been taken back already, and stay so, are not offered again. The reader must
// be allowed to change cards exactly if rec.Cards is set.
func PlanUndo(ctx context.Context, r Reader, rec Record, all []Record) (PostPlan, error) {
	i := slices.IndexFunc(all, func(a Record) bool { return a.ID == rec.ID })
	if i < 0 {
		return PostPlan{}, fmt.Errorf("there is no write %d", rec.ID)
	}
	rec = all[i]
	if rec.State == Failed {
		return PostPlan{}, fmt.Errorf("write %d failed, so there is nothing to take back", rec.ID)
	}
	left, by := inForce(all, rec)
	if len(left) == 0 && by != 0 {
		return PostPlan{}, fmt.Errorf("write %d was already taken back by write %d", rec.ID, by)
	}
	p := PostPlan{Post: Post{Document: rec.Document}, Undoes: rec.ID, Cards: rec.Cards}
	post, err := r.Read(ctx, rec.Document.Ref())
	gone := errors.Is(err, ErrGone)
	if err != nil && !gone {
		return PostPlan{}, fmt.Errorf("read %s %q: %w", rec.Document.Kind, rec.Document.Title, err)
	}
	if !gone {
		p.Post = post
	}
	for _, e := range left {
		back := e.reverse()
		// Plan makes no such record. If there is one, which use had which text is not known.
		mixed := slices.ContainsFunc(rec.Edits, func(o Edit) bool {
			return o.Image == e.Image && o.Role == e.Role && o.New == e.New && o.Old != e.Old
		})
		reason := ""
		switch {
		case gone:
			reason = fmt.Sprintf("the %s is no longer on the site", rec.Document.Kind)
		case uses(post.Editable, back.Image, back.Role, back.Old) == 0:
			reason = "the alt text is no longer the one that was written"
		case mixed:
			reason = "this write gave different old alt texts the same new one, so they cannot be put back exactly; see the kept copy"
		default:
			reason = p.take(r, back)
		}
		if reason != "" {
			p.Left = append(p.Left, Left{library.ImageUse{URL: back.Image, Role: back.Role, Alt: back.Old}, reason, false, ""})
		}
	}
	return p, nil
}
