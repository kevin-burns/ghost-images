package web

import (
	"context"
	"net/http"
	"slices"
	"strconv"

	"github.com/kevin-burns/ghost-images/internal/audit"
	"github.com/kevin-burns/ghost-images/internal/suggest"
)

func reviewPath(id int64) string { return "/review?id=" + strconv.FormatInt(id, 10) }

// counts are how far the review is.
type counts struct{ Open, Accepted, Rejected int }

func countStates(items []suggest.Item) counts {
	var c counts
	for _, i := range items {
		switch i.State {
		case suggest.Open:
			c.Open++
		case suggest.Accepted:
			c.Accepted++
		case suggest.Rejected:
			c.Rejected++
		}
	}
	return c
}

// listed returns the suggestions that the review is about.
func listed(ctx context.Context, idx Index) ([]suggest.Item, error) {
	report, err := audit.AltTextIn(ctx, idx)
	if err != nil {
		return nil, err
	}
	return suggest.List(ctx, idx, report.Findings)
}

func position(items []suggest.Item, id int64) int {
	return slices.IndexFunc(items, func(i suggest.Item) bool { return i.ID == id })
}

// nextOpen returns the first open suggestion after position n, going round, other than the
// one at n; or nil.
func nextOpen(items []suggest.Item, n int) *suggest.Item {
	for step := 1; step <= len(items); step++ {
		if at := (n + step) % len(items); at != n && items[at].State == suggest.Open {
			return &items[at]
		}
	}
	return nil
}

type reviewData struct {
	Counts counts
	Total  int
	// Item is the suggestion shown, or nil if there is none to show.
	Item       *suggest.Item
	Picture    picture
	Text       string
	Error      string
	Limit      int
	Back, Skip string
}

// review is the page for the suggestion with the id, or for the first open one if id is 0.
func (s *Server) review(items []suggest.Item, id int64) (reviewData, error) {
	data := reviewData{Counts: countStates(items), Total: len(items), Limit: suggest.MaxLength}
	n := -1
	if id != 0 {
		if n = position(items, id); n < 0 {
			return data, notFound("There is no such suggestion.")
		}
	} else if first := nextOpen(items, -1); first != nil {
		n = position(items, first.ID)
	}
	if n < 0 {
		return data, nil
	}
	item := items[n]
	data.Item, data.Text = &item, item.Text
	data.Picture = s.picture(item.Image, item.Placement.Use.Alt, false)
	if n > 0 {
		data.Back = reviewPath(items[n-1].ID)
	}
	if next := nextOpen(items, n); next != nil {
		data.Skip = reviewPath(next.ID)
	}
	return data, nil
}

func (s *Server) reviewPage(r *http.Request) (answer, error) {
	idx, _, err := s.library(r)
	if err != nil {
		return answer{}, err
	}
	items, err := listed(r.Context(), idx)
	if err != nil {
		return answer{}, err
	}
	var id int64
	if text := r.URL.Query().Get("id"); text != "" {
		if id, err = strconv.ParseInt(text, 10, 64); err != nil {
			return answer{}, notFound("There is no such suggestion.")
		}
	}
	data, err := s.review(items, id)
	if err != nil {
		return answer{}, err
	}
	return show("review", "Review alt text", "review", data), nil
}

func (s *Server) suggestionsPage(r *http.Request) (answer, error) {
	idx, _, err := s.library(r)
	if err != nil {
		return answer{}, err
	}
	items, err := listed(r.Context(), idx)
	if err != nil {
		return answer{}, err
	}
	return show("suggestions", "All suggestions", "review", struct {
		Counts counts
		Items  paged[suggest.Item]
	}{countStates(items), paginate(r, "page", items)}), nil
}

// decide records what the owner did with a suggestion.
func (s *Server) decide(r *http.Request) (answer, error) {
	idx, _, err := s.library(r)
	if err != nil {
		return answer{}, err
	}
	ctx := r.Context()
	items, err := listed(ctx, idx)
	if err != nil {
		return answer{}, err
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	n := position(items, id)
	if err != nil || n < 0 {
		return answer{}, notFound("There is no such suggestion.")
	}
	text := r.PostForm.Get("text")
	switch action := r.PostForm.Get("action"); {
	case action == "reject":
		_, err = suggest.Reject(ctx, idx, items, []int64{id})
	case (action == "accept" || action == "edit") && r.PostForm.Has("text"):
		// A text that was changed is not thrown away, whichever of the two was pressed.
		if _, err = suggest.AcceptAs(ctx, idx, items, id, text, "you"); err != nil {
			// The page again, with the reason and what was typed.
			data, dataErr := s.review(items, id)
			if dataErr != nil {
				return answer{}, dataErr
			}
			data.Text, data.Error = text, s.reason(err)
			a := show("review", "Review alt text", "review", data)
			a.code = http.StatusUnprocessableEntity
			return a, nil
		}
	case action == "accept":
		_, err = suggest.Accept(ctx, idx, items, []int64{id})
	default:
		return answer{}, problem{http.StatusBadRequest, errNoAction}
	}
	if err != nil {
		return answer{}, err
	}
	if r.PostForm.Get("from") == "all" {
		page, _ := strconv.Atoi(r.PostForm.Get("page")) // anything else means the first page
		if page > 1 {
			return goTo("/review/all?page=" + strconv.Itoa(page)), nil
		}
		return goTo("/review/all"), nil
	}
	if next := nextOpen(items, n); next != nil {
		return goTo(reviewPath(next.ID)), nil
	}
	return goTo("/review"), nil
}
