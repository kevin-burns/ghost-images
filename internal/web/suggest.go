package web

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"

	"github.com/kevin-burns/ghost-images/internal/audit"
	"github.com/kevin-burns/ghost-images/internal/library"
	"github.com/kevin-burns/ghost-images/internal/suggest"
)

var errNoAction = errors.New("the form says nothing to do")

// request is what the form for suggestions asks for.
type request struct {
	Model  string
	Drafts bool
	Limit  string
}

func requestFrom(v url.Values) request {
	return request{v.Get("model"), v.Get("drafts") != "", v.Get("limit")}
}

type suggestData struct {
	request
	Error string
}

// form is the page with the form, and why it cannot go on if err is set.
func (s *Server) form(req request, err error) answer {
	data := suggestData{request: req}
	a := show("suggest", "Get suggestions", "review", data)
	if err != nil {
		data.Error = s.reason(err)
		a.view.Data, a.code = data, http.StatusUnprocessableEntity
	}
	return a
}

func (s *Server) suggestPage(r *http.Request) (answer, error) {
	idx, _, err := s.library(r)
	if err != nil {
		return answer{}, err
	}
	model, err := suggest.RememberedModel(r.Context(), idx)
	if err != nil {
		return answer{}, err
	}
	return s.form(request{Model: model}, nil), nil
}

// asking is a run that can be started.
type asking struct {
	choice suggest.Choice
	model  suggest.LocatedModel
	source library.Source
	req    suggest.Request
}

// prepare checks a request as the command does, without changing anything.
func (s *Server) prepare(ctx context.Context, idx Index, form request) (asking, error) {
	var a asking
	var err error
	a.req.Drafts = form.Drafts
	if form.Limit != "" {
		if a.req.Limit, err = strconv.Atoi(form.Limit); err != nil || a.req.Limit < 0 {
			return a, errors.New("the limit must be a number, and not a negative one")
		}
	}
	a.choice, err = suggest.ChooseModel(ctx, idx, form.Model)
	if errors.Is(err, suggest.ErrNoModel) {
		return a, errors.New("give a model")
	}
	if err != nil {
		return a, err
	}
	if a.source, err = s.cfg.Connect(); err != nil {
		return a, err
	}
	if a.model, err = s.cfg.Model(ctx, a.choice.Provider, a.choice.Model); err != nil {
		return a, err
	}
	report, err := audit.AltTextIn(ctx, idx)
	a.req.Findings = report.Findings
	return a, err
}

func (s *Server) confirmPage(r *http.Request) (answer, error) {
	idx, _, err := s.library(r)
	if err != nil {
		return answer{}, err
	}
	form := requestFrom(r.URL.Query())
	a, err := s.prepare(r.Context(), idx, form)
	if err != nil {
		return s.form(form, err), nil
	}
	todo, drafts, err := suggest.Pick(r.Context(), idx, a.req)
	if err != nil {
		return answer{}, err
	}
	form.Model = a.choice.Name
	return show("confirm", "Get suggestions", "review", struct {
		request
		Places, LeftOut int
		Receiver        string
	}{form, len(todo), drafts, a.model.Where()}), nil
}

func (s *Server) startSuggest(r *http.Request) (answer, error) {
	idx, _, err := s.library(r)
	if err != nil {
		return answer{}, err
	}
	if err := s.jobs.busy(); err != nil {
		return answer{}, err
	}
	form := requestFrom(r.PostForm)
	a, err := s.prepare(r.Context(), idx, form)
	if err != nil {
		return s.form(form, err), nil
	}
	err = s.jobs.start(suggesting, func(ctx context.Context, update func(func(*status))) error {
		return s.ask(ctx, idx, a, update)
	}, s.reason)
	return goTo(suggesting.path()), err
}

// ask runs the suggestions and reports how far it is.
func (s *Server) ask(ctx context.Context, idx Index, a asking, update func(func(*status))) error {
	if err := a.choice.Remember(ctx, idx); err != nil {
		return err
	}
	receiver := "The images stay on this computer."
	if where := a.model.Where(); where != "" {
		what := "Images and the text around them"
		if a.req.Drafts {
			what += ", drafts included,"
		}
		receiver = what + " are sent to " + where + "."
	}
	update(func(st *status) { st.Notes = []string{"Model: " + a.choice.Name + ". " + receiver} })

	res, err := suggest.Run{
		Source: a.source, Files: s.cfg.Images, Model: a.model, Store: idx, Now: s.cfg.Now,
		Progress: func(n, of int, p library.Placement) {
			update(func(st *status) {
				st.last = s.cfg.Now()
				if n == 1 {
					st.first = st.last
				}
				st.Done, st.Total, st.Added = n-1, of, n-1-st.Failed
				st.File = library.FileName(p.Use.URL)
			})
		},
		Failed: func(f suggest.Failure) {
			update(func(st *status) {
				st.fail(failure{library.FileName(f.Placement.Use.URL), s.reason(f.Err)})
			})
		},
	}.Do(ctx, a.req)
	update(func(st *status) {
		st.Added, st.Done, st.File = len(res.Added), len(res.Added)+st.Failed, ""
		if res.Drafts > 0 {
			st.Notes = append(st.Notes, count(res.Drafts, "place")+" in drafts left out.")
		}
		if res.Stopped {
			st.Notes = append(st.Notes, "The model failed several times in a row, so the rest was not tried.")
		}
	})
	return err
}

func (s *Server) runPage(*http.Request) (answer, error) {
	return show("run", "Suggestions", "review", s.lastWork(suggesting)), nil
}
