package web

import (
	"context"
	"fmt"
	"net/http"

	"github.com/kevin-burns/ghost-images/internal/library"
)

func (s *Server) startRefresh(r *http.Request) (answer, error) {
	if err := s.jobs.busy(); err != nil {
		return answer{}, err
	}
	// Before the index is made, so that a wrong setting leaves no file behind.
	src, err := s.cfg.Connect()
	if err != nil {
		return answer{}, err
	}
	idx, err := s.open(r.Context(), true)
	if err != nil {
		return answer{}, err
	}
	err = s.jobs.start(refreshing, func(ctx context.Context, update func(func(*status))) error {
		res, err := library.Refresh(ctx, src, idx, false, s.cfg.Now())
		if err != nil {
			return err
		}
		notes, err := refreshNotes(ctx, idx, res)
		update(func(st *status) { st.Notes = notes })
		return err
	}, s.reason)
	return goTo(refreshing.path()), err
}

// refreshNotes says what a refresh did, and what it could not find out.
func refreshNotes(ctx context.Context, idx Index, res library.Result) ([]string, error) {
	notes := []string{fmt.Sprintf("%d added, %d updated, %d removed, %d unchanged posts and pages.", res.Added, res.Updated, res.Removed, res.Unchanged)}
	images, err := idx.Images(ctx)
	if err != nil {
		return notes, err
	}
	unknown := 0
	for _, i := range images {
		if i.Original == "" {
			unknown++
		}
	}
	if unknown > 0 {
		notes = append(notes, count(unknown, "image")+" could not be checked for an original file. The next refresh tries again.")
	}
	return notes, nil
}

func (s *Server) refreshPage(*http.Request) (answer, error) {
	var data *status
	if last, ok := s.jobs.last(refreshing); ok {
		data = &last
	}
	return show("refresh", "Refresh", "library", data), nil
}
