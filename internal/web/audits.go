package web

import (
	"context"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/kevin-burns/ghost-images/internal/audit"
	"github.com/kevin-burns/ghost-images/internal/library"
)

// checks are the last results of the audits that ask other servers. They stay in memory.
type checks struct {
	mu               sync.Mutex
	broken           *audit.BrokenReport
	duplicates       *audit.DuplicateReport
	brokenAt, sameAt time.Time
}

func (c *checks) lastBroken() (*audit.BrokenReport, time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.broken, c.brokenAt
}

func (c *checks) lastDuplicates() (*audit.DuplicateReport, time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.duplicates, c.sameAt
}

// row is one audit in the overview.
type row struct {
	Name, What, Link string
	// Summary is empty until the audit has run.
	Summary string
	// Share is the part with a problem, in percent.
	Share int
	// Check is the address that runs the audit, if it has to be run.
	Check string
}

func share(n, of int) int {
	if n == 0 || of == 0 {
		return 0
	}
	return max(1, 100*n/of)
}

func (s *Server) auditsPage(r *http.Request) (answer, error) {
	idx, _, err := s.library(r)
	if err != nil {
		return answer{}, err
	}
	ctx := r.Context()
	alt, err := audit.AltTextIn(ctx, idx)
	if err != nil {
		return answer{}, err
	}
	docs, err := idx.Documents(ctx)
	if err != nil {
		return answer{}, err
	}
	uses, err := idx.AllUses(ctx)
	if err != nil {
		return answer{}, err
	}
	cards, external := audit.SocialCards(docs), audit.External(uses, s.cfg.Storage)
	rows := []row{
		{Name: "Alt text", What: "Missing or weak alt text. Screen readers read it aloud.", Link: "/audits/alt-text",
			Summary: fmt.Sprintf("%d of %s", len(alt.Findings), count(alt.Checked, "place")), Share: share(len(alt.Findings), alt.Checked)},
		{Name: "Social cards", What: "Posts whose shared link lacks its own image.", Link: "/audits/social-cards",
			Summary: fmt.Sprintf("%d of %s", len(cards.Findings), count(cards.Checked, "post and page")), Share: share(len(cards.Findings), cards.Checked)},
		{Name: "External images", What: "Images on a server that is not yours.", Link: "/audits/external-images",
			Summary: fmt.Sprintf("%d of %s", len(external.Images), count(external.Checked, "image")), Share: share(len(external.Images), external.Checked)},
	}
	broken := row{Name: "Broken images", What: "Images that no longer load. Checking asks for every image.", Link: "/audits/broken-images", Check: "/audits/broken-images/check"}
	if report, at := s.checks.lastBroken(); report != nil {
		broken.Summary = fmt.Sprintf("%d broken, %d could not be checked, of %d, at %s", len(report.Broken), len(report.Unknown), report.Checked, when(at))
		broken.Share = share(len(report.Broken), report.Checked)
	}
	same := row{Name: "Duplicates", What: "Images uploaded more than once. Checking reads files of equal size.", Link: "/audits/duplicates", Check: "/audits/duplicates/check"}
	if report, at := s.checks.lastDuplicates(); report != nil {
		same.Summary = fmt.Sprintf("%s of the same file, %d of the same name only, at %s", count(len(report.SameFile), "group"), len(report.SameName), when(at))
		same.Share = share(len(report.SameFile), report.Checked)
	}
	return show("audits", "Audits", "audits", append(rows, broken, same)), nil
}

// post is the alt-text findings of one post or page.
type post struct {
	Document library.Document
	Findings []audit.Finding
}

type auditData struct {
	Coverage library.Coverage
	// Posts and Alt are for alt-text, Cards and CardList for social-cards.
	Alt      audit.AltTextReport
	Posts    paged[post]
	Cards    audit.CardReport
	CardList paged[audit.CardFinding]
	// Checked is how many images the other audits looked at.
	Checked  int
	External paged[audit.ImageFinding]
	// Done is set once an audit that has to be run has a result, from At.
	Done               bool
	At                 time.Time
	Broken, Unknown    paged[audit.ImageFinding]
	Brokens, Unknowns  int
	SameFile, SameName paged[[]library.Image]
	// Work is how the latest run of the audit went.
	Work *status
}

func (s *Server) auditPage(r *http.Request) (answer, error) {
	idx, cov, err := s.library(r)
	if err != nil {
		return answer{}, err
	}
	ctx := r.Context()
	data := auditData{Coverage: cov}
	name := r.PathValue("audit")
	title := ""
	switch name {
	case "alt-text":
		title = "Alt text"
		err = altTextAudit(ctx, r, idx, &data)
	case "social-cards":
		title = "Social cards"
		var docs []library.Document
		if docs, err = idx.Documents(ctx); err == nil {
			data.Cards = audit.SocialCards(docs)
			data.CardList = paginate(r, "page", data.Cards.Findings)
		}
	case "external-images":
		title = "External images"
		var uses []library.Placement
		if uses, err = idx.AllUses(ctx); err == nil {
			report := audit.External(uses, s.cfg.Storage)
			data.Checked, data.External = report.Checked, paginate(r, "page", report.Images)
		}
	case "broken-images":
		title = "Broken images"
		if report, at := s.checks.lastBroken(); report != nil {
			data.Done, data.At, data.Checked = true, at, report.Checked
			data.Brokens, data.Unknowns = len(report.Broken), len(report.Unknown)
			data.Broken, data.Unknown = paginate(r, "page", report.Broken), paginate(r, "unknown", report.Unknown)
		}
		data.Work = s.lastWork(checking)
	case "duplicates":
		title = "Duplicates"
		if report, at := s.checks.lastDuplicates(); report != nil {
			data.Done, data.At, data.Checked = true, at, report.Checked
			data.Brokens, data.Unknowns = len(report.SameFile), len(report.SameName)
			data.SameFile, data.SameName = paginate(r, "page", report.SameFile), paginate(r, "names", report.SameName)
			data.Unknown = paginate(r, "unknown", report.Unknown)
		}
		data.Work = s.lastWork(comparing)
	default:
		return answer{}, notFound("There is no such audit.")
	}
	if err != nil {
		return answer{}, err
	}
	return show(name, title, "audits", data), nil
}

func (s *Server) lastWork(k kind) *status {
	if last, ok := s.jobs.last(k); ok {
		return &last
	}
	return nil
}

func altTextAudit(ctx context.Context, r *http.Request, idx Index, data *auditData) error {
	report, err := audit.AltTextIn(ctx, idx)
	if err != nil {
		return err
	}
	var posts []post
	for _, f := range report.Findings {
		if n := len(posts); n == 0 || posts[n-1].Document.Ref() != f.Placement.Document.Ref() {
			posts = append(posts, post{Document: f.Placement.Document})
		}
		posts[len(posts)-1].Findings = append(posts[len(posts)-1].Findings, f)
	}
	data.Alt, data.Posts = report, paginate(r, "page", posts)
	return nil
}

func (s *Server) startCheck(r *http.Request) (answer, error) {
	idx, _, err := s.library(r)
	if err != nil {
		return answer{}, err
	}
	var k kind
	var check func(context.Context) error
	switch r.PathValue("audit") {
	case "broken-images":
		k, check = checking, func(ctx context.Context) error {
			uses, err := idx.AllUses(ctx)
			if err != nil {
				return err
			}
			report, err := audit.Broken(ctx, s.cfg.Checker, uses)
			if err != nil {
				return fmt.Errorf("check the images: %w", err)
			}
			s.checks.mu.Lock()
			defer s.checks.mu.Unlock()
			s.checks.broken, s.checks.brokenAt = &report, s.cfg.Now()
			return nil
		}
	case "duplicates":
		k, check = comparing, func(ctx context.Context) error {
			images, err := idx.Images(ctx)
			if err != nil {
				return err
			}
			uses, err := idx.AllUses(ctx)
			if err != nil {
				return err
			}
			report, err := audit.Duplicates(ctx, s.cfg.Files, images, uses)
			if err != nil {
				return fmt.Errorf("compare the images: %w", err)
			}
			s.checks.mu.Lock()
			defer s.checks.mu.Unlock()
			s.checks.duplicates, s.checks.sameAt = &report, s.cfg.Now()
			return nil
		}
	default:
		return answer{}, notFound("There is no such audit.")
	}
	err = s.jobs.start(k, func(ctx context.Context, _ func(func(*status))) error { return check(ctx) }, s.reason)
	return goTo(k.path()), err
}
