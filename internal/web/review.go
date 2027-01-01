package web

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/kevin-burns/ghost-images/internal/audit"
	"github.com/kevin-burns/ghost-images/internal/library"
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
	Item    *suggest.Item
	Picture picture
	Text    string
	Error   string
	// Said is what was decided just before.
	Said       string
	Limit      int
	Back, Skip string
	// NoKeys is set if the owner turned the single keys off.
	NoKeys bool
}

// shortcutSetting is where the index keeps whether the single keys are off. The browser cannot
// keep it, because its storage belongs to an address, and the app has a new one at each launch.
const shortcutSetting = "shortcuts"

func (s *Server) setShortcuts(r *http.Request) (answer, error) {
	idx, _, err := s.library(r)
	if err != nil {
		return answer{}, err
	}
	value := "off"
	if r.PostForm.Get("on") == "1" {
		value = "on"
	}
	return goTo("/review"), idx.SetSetting(r.Context(), shortcutSetting, value)
}

// review is the page for the suggestion with the id, or for the first open one if id is 0.
func (s *Server) review(ctx context.Context, idx Index, items []suggest.Item, id int64) (reviewData, error) {
	data := reviewData{Counts: countStates(items), Total: len(items), Limit: suggest.MaxLength}
	keys, err := idx.Setting(ctx, shortcutSetting)
	if err != nil {
		return data, err
	}
	data.NoKeys = keys == "off"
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
	data, err := s.review(r.Context(), idx, items, id)
	if err != nil {
		return answer{}, err
	}
	if done, err := strconv.ParseInt(r.URL.Query().Get("done"), 10, 64); err == nil {
		data.Said = said(items, done)
	}
	return reviewAnswer(data), nil
}

func reviewAnswer(data reviewData) answer {
	title := "Review alt text"
	if data.Item != nil {
		title = "Review " + data.Picture.Name
	}
	return show("review", title, "review", data)
}

// said is what became of a suggestion, or "" while it is open.
func said(items []suggest.Item, id int64) string {
	n := position(items, id)
	if n < 0 {
		return ""
	}
	name := library.FileName(items[n].Image)
	switch items[n].State {
	case suggest.Accepted:
		return "Accepted " + name + "."
	case suggest.Rejected:
		return "Rejected " + name + "."
	}
	return ""
}

// lines gives a text the line ends it is stored with. A form sends them the other way.
func lines(text string) string { return strings.ReplaceAll(text, "\r\n", "\n") }

// again is the review page once more, with the reason and what was typed.
func (s *Server) again(ctx context.Context, idx Index, items []suggest.Item, id int64, code int, typed string, reason error) (answer, error) {
	data, err := s.review(ctx, idx, items, id)
	if err != nil {
		return answer{}, err
	}
	data.Text, data.Error = typed, s.reason(reason)
	a := reviewAnswer(data)
	a.code = code
	return a, nil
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
	text, action := r.PostForm.Get("text"), r.PostForm.Get("action")
	// What is accepted must be what the page showed: the text can have changed since.
	stored, shown := items[n].Text, lines(r.PostForm.Get("shown"))
	if (action == "accept" || action == "edit") && (r.PostForm.Has("shown") || r.PostForm.Has("text")) && shown != lines(stored) {
		if !r.PostForm.Has("text") || lines(text) == shown {
			text = stored // nothing was typed, so the current text is offered
		}
		return s.again(ctx, idx, items, id, http.StatusConflict, text,
			fmt.Errorf("the text changed while this page was open. It now reads “%s”. Check it, and accept again", stored))
	}
	switch {
	case action == "reject":
		_, err = suggest.Reject(ctx, idx, items, []int64{id})
	case (action == "accept" || action == "edit") && r.PostForm.Has("text"):
		// A text that was changed is not thrown away, whichever of the two was pressed.
		if _, err = suggest.AcceptAs(ctx, idx, items, id, text, "you"); err != nil {
			return s.again(ctx, idx, items, id, http.StatusUnprocessableEntity, text, err)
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
		to := "/review/all"
		page, _ := strconv.Atoi(r.PostForm.Get("page")) // anything else means the first page
		if page > 1 {
			to += "?page=" + strconv.Itoa(page)
		}
		return goTo(to + "#s" + strconv.FormatInt(id, 10)), nil // back to where the decision was made
	}
	done := "done=" + strconv.FormatInt(id, 10)
	if next := nextOpen(items, n); next != nil {
		return goTo(reviewPath(next.ID) + "&" + done), nil
	}
	return goTo("/review?" + done), nil
}
