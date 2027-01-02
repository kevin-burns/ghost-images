package web

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/kevin-burns/altsheet/internal/change"
	"github.com/kevin-burns/altsheet/internal/library"
	"github.com/kevin-burns/altsheet/internal/suggest"
	"github.com/kevin-burns/altsheet/internal/writing"
)

const (
	// planAge is how long a plan is shown before the posts are read again.
	planAge = 10 * time.Minute
	// keptLeft is how many entries a list of what is left out shows.
	keptLeft = 60
	// lastRefreshTimeout is how long a refresh gets when the program ends.
	lastRefreshTimeout = 30 * time.Second
)

// options are what the owner allowed for the next run.
type options struct{ Replace, Cards bool }

// sitePlan is a plan with what it was made from.
type sitePlan struct {
	options
	// from identifies the accepted texts and the options, to see when they have changed.
	from  string
	at    time.Time
	posts []change.PostPlan
}

// notice says that a run wrote nothing because the plan was no longer the one that was confirmed.
// It stays until the owner goes on, also if the plan is made once more.
type notice struct {
	at time.Time
	// differs names the posts that are not as they were.
	differs []string
}

// changing is what the server remembers about writing. It is guarded by Server.changeMu.
type changing struct {
	options options
	plan    *sitePlan
	outcome *outcome
	notice  *notice
}

func (s *Server) changing() changing {
	s.changeMu.Lock()
	defer s.changeMu.Unlock()
	return s.change
}

func (s *Server) remember(do func(*changing)) {
	s.changeMu.Lock()
	defer s.changeMu.Unlock()
	do(&s.change)
}

func digest(v any) (string, error) {
	data, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), nil
}

// origin identifies what a plan is made from.
func origin(wishes []change.Wish, o options) (string, error) {
	type wish struct {
		Ref  library.Ref
		At   time.Time
		Edit change.Edit
	}
	var all []wish
	for _, w := range wishes {
		u := w.Placement.Use
		all = append(all, wish{w.Placement.Document.Ref(), w.Placement.Document.UpdatedAt.UTC(), change.Edit{Image: u.URL, Role: u.Role, Old: u.Alt, New: w.Text}})
	}
	return digest(struct {
		Wishes  []wish
		Options options
	}{all, o})
}

// fingerprint identifies what the plans would write. A confirmation holds it, so that nothing is
// written but what was shown.
func fingerprint(plans []change.PostPlan) (string, error) {
	type post struct {
		Ref    library.Ref
		At     time.Time
		Edits  []change.Edit
		Places int
		Undoes int64
		Cards  bool
	}
	var all []post
	for _, p := range withEdits(plans) {
		all = append(all, post{p.Post.Ref(), p.Post.UpdatedAt.UTC(), p.Edits, textCount(p.Post, p.Edits), p.Undoes, p.Cards})
	}
	return digest(all)
}

func withEdits(plans []change.PostPlan) []change.PostPlan {
	return slices.DeleteFunc(slices.Clone(plans), func(p change.PostPlan) bool { return len(p.Edits) == 0 })
}

// textCount counts the alt texts that the edits change in a post.
func textCount(post change.Post, edits []change.Edit) int {
	n := 0
	for _, e := range edits {
		all, _ := post.Places(e)
		n += all
	}
	return n
}

// counting tells about each document that has been read.
type counting struct {
	change.Reader
	read func()
}

func (c counting) Read(ctx context.Context, ref library.Ref) (change.Post, error) {
	p, err := c.Reader.Read(ctx, ref)
	c.read()
	return p, err
}

// makePlan reads the posts that the accepted texts are for.
func (s *Server) makePlan(ctx context.Context, idx Index, reader change.Reader, o options, update func(func(*status))) (*sitePlan, error) {
	wishes, err := writing.Wishes(ctx, idx)
	if err != nil {
		return nil, err
	}
	from, err := origin(wishes, o)
	if err != nil {
		return nil, err
	}
	if update != nil {
		refs := map[library.Ref]bool{}
		for _, w := range wishes {
			refs[w.Placement.Document.Ref()] = true
		}
		update(func(st *status) { st.Total, st.first = len(refs), s.cfg.Now() })
		reader = counting{reader, func() {
			update(func(st *status) { st.Done, st.last = st.Done+1, s.cfg.Now() })
		}}
	}
	posts, err := change.Plan(ctx, reader, wishes, o.Replace)
	if err != nil {
		return nil, err
	}
	return &sitePlan{options: o, from: from, at: s.cfg.Now(), posts: posts}, nil
}

// readPosts starts to make a plan.
func (s *Server) readPosts(idx Index) error {
	o := s.changing().options
	reader, err := s.cfg.Planner(o.Cards)
	if err != nil {
		return err
	}
	return s.jobs.start(planning, func(ctx context.Context, update func(func(*status))) error {
		p, err := s.makePlan(ctx, idx, reader, o, update)
		if err != nil {
			return err
		}
		s.remember(func(c *changing) { c.plan = p })
		return nil
	}, s.reason)
}

func (s *Server) startPlan(r *http.Request) (answer, error) {
	idx, _, err := s.library(r)
	if err != nil {
		return answer{}, err
	}
	if err := s.readPosts(idx); err != nil {
		return answer{}, err
	}
	s.remember(func(c *changing) { c.notice = nil })
	return goTo(planning.path()), nil
}

func (s *Server) setOption(r *http.Request) (answer, error) {
	idx, _, err := s.library(r)
	if err != nil {
		return answer{}, err
	}
	if err := s.jobs.busy(); err != nil { // the work that goes on has its own options
		return answer{}, err
	}
	on := r.PostForm.Get("on") == "1"
	known := true
	s.remember(func(c *changing) {
		c.notice = nil
		switch r.PostForm.Get("option") {
		case "replace":
			c.options.Replace = on
		case "cards":
			c.options.Cards = on
		default:
			known = false
		}
	})
	if !known {
		return answer{}, problem{http.StatusBadRequest, errNoAction}
	}
	return goTo(planning.path()), s.readPosts(idx)
}

// textRow is one alt text on the pages about changes.
type textRow struct {
	Document library.Document
	Picture  picture
	Image    string
	Role     library.Role
	Old, New string
	// Note says where a change is made in more than one place, or in a card.
	Note string
	// Edit is the page to change the accepted text, or "".
	Edit   string
	Reason string
}

type postRows struct {
	Document library.Document
	Rows     []textRow
}

// leftGroup is what is left out for one reason.
type leftGroup struct {
	Why  change.Why
	Rows []textRow
	More int
}

// amount is a number of alt texts and of the documents they are in.
type amount struct{ Texts, Posts, Pages, Published int }

// Places names the documents, such as "2 posts and 1 page".
func (a amount) Places() string {
	switch {
	case a.Pages == 0:
		return count(a.Posts, "post")
	case a.Posts == 0:
		return count(a.Pages, "page")
	}
	return count(a.Posts, "post") + " and " + count(a.Pages, "page")
}

// Documents is how many posts and pages there are.
func (a amount) Documents() int { return a.Posts + a.Pages }

func (a *amount) add(d library.Document, texts int) {
	a.Texts += texts
	if d.Kind == library.KindPage {
		a.Pages++
	} else {
		a.Posts++
	}
	if d.Status == "published" {
		a.Published++
	}
}

func amountOf(plans []change.PostPlan) amount {
	var a amount
	for _, p := range withEdits(plans) {
		a.add(p.Post.Document, textCount(p.Post, p.Edits))
	}
	return a
}

func (s *Server) editRows(p change.PostPlan, accepted map[suggest.Place]suggest.Item) []textRow {
	var rows []textRow
	for _, e := range p.Edits {
		v := textRow{Document: p.Post.Document, Picture: s.picture(e.Image, "", true), Image: e.Image, Role: e.Role, Old: e.Old, New: e.New}
		switch all, inCards := p.Post.Places(e); {
		case all > 1 && inCards > 0:
			v.Note = fmt.Sprintf("%d places, %d in a card", all, inCards)
		case all > 1:
			v.Note = fmt.Sprintf("%d places", all)
		case inCards > 0:
			v.Note = "in a card"
		}
		if i, ok := accepted[suggest.Place{Document: p.Post.Ref(), Image: e.Image, Role: e.Role}]; ok {
			v.Edit = reviewPath(i.ID)
		}
		rows = append(rows, v)
	}
	return rows
}

// leftGroups sorts what the plans leave out by what the owner can do about it.
func (s *Server) leftGroups(plans []change.PostPlan, accepted map[suggest.Place]suggest.Item) (groups []leftGroup, n int) {
	by := map[change.Why][]textRow{}
	for _, p := range plans {
		for _, l := range p.Left {
			n++
			v := textRow{Document: p.Post.Document, Picture: s.picture(l.Use.URL, "", true), Image: l.Use.URL, Role: l.Use.Role, Old: l.Use.Alt, Reason: l.Reason}
			if i, ok := accepted[suggest.Place{Document: p.Post.Ref(), Image: l.Use.URL, Role: l.Use.Role}]; ok {
				v.New, v.Edit = i.Text, reviewPath(i.ID)
			}
			by[l.Why] = append(by[l.Why], v)
		}
	}
	for _, why := range []change.Why{change.Weak, change.InCards, change.Stale, ""} {
		if rows := by[why]; len(rows) > 0 {
			shown := rows[:min(len(rows), keptLeft)]
			groups = append(groups, leftGroup{why, shown, len(rows) - len(shown)})
		}
	}
	return groups, n
}

type changesData struct {
	// Reading is the work of making the plan, if it goes on, or if it did not succeed.
	Reading *status
	// Waiting is set while other work is in the way.
	Waiting bool
	// Accepted is how many accepted texts wait.
	Accepted int
	Plan     bool
	At       time.Time
	amount
	options
	Items     paged[postRows]
	Left      []leftGroup
	LeftCount int
	Changed   bool
	Differs   []string
}

func (s *Server) changesPage(r *http.Request) (answer, error) {
	idx, _, err := s.library(r)
	if err != nil {
		return answer{}, err
	}
	ctx := r.Context()
	c := s.changing()
	page := func(d changesData) (answer, error) {
		if c.notice != nil && s.cfg.Now().Sub(c.notice.at) < planAge {
			d.Changed, d.Differs = true, c.notice.differs
		}
		return show("changes", "Changes", "changes", d), nil
	}

	if now, ok := s.jobs.current(); ok && now.Running() {
		if now.Kind == planning {
			return page(changesData{Reading: &now})
		}
		return page(changesData{Waiting: true})
	}
	wishes, err := writing.Wishes(ctx, idx)
	if err != nil {
		return answer{}, err
	}
	if len(wishes) == 0 {
		return page(changesData{})
	}
	from, err := origin(wishes, c.options)
	if err != nil {
		return answer{}, err
	}
	if c.plan == nil || c.plan.from != from || s.cfg.Now().Sub(c.plan.at) > planAge {
		// A read that did not succeed is not tried again by itself: the page would never rest.
		if last, ok := s.jobs.last(planning); ok && last.State != done && (c.plan == nil || last.Ended.After(c.plan.at)) {
			return page(changesData{Reading: &last, Accepted: len(wishes)})
		}
		return goTo(planning.path()), s.readPosts(idx)
	}

	accepted, err := acceptedItems(ctx, idx)
	if err != nil {
		return answer{}, err
	}
	var posts []postRows
	shown := paginate(r, "page", withEdits(c.plan.posts))
	for _, p := range shown.Items {
		posts = append(posts, postRows{p.Post.Document, s.editRows(p, accepted)})
	}
	d := changesData{
		Accepted: len(wishes), Plan: true, At: c.plan.at, amount: amountOf(c.plan.posts), options: c.plan.options,
		Items: paged[postRows]{posts, shown.First, shown.Total, shown.Number, shown.Last, shown.Previous, shown.Next},
	}
	d.Left, d.LeftCount = s.leftGroups(c.plan.posts, accepted)
	return page(d)
}

func acceptedItems(ctx context.Context, idx Index) (map[suggest.Place]suggest.Item, error) {
	items, err := listed(ctx, idx)
	if err != nil {
		return nil, err
	}
	out := map[suggest.Place]suggest.Item{}
	for _, i := range items {
		if i.State == suggest.Accepted {
			out[i.Place] = i
		}
	}
	return out, nil
}

// confirmWrite asks before a run.
func (s *Server) confirmWrite(r *http.Request) (answer, error) {
	c := s.changing()
	if c.plan == nil || len(withEdits(c.plan.posts)) == 0 {
		return goTo(planning.path()), nil
	}
	s.remember(func(c *changing) { c.notice = nil })
	shown, err := fingerprint(c.plan.posts)
	if err != nil {
		return answer{}, err
	}
	var posts []writtenRow
	for _, p := range withEdits(c.plan.posts) {
		posts = append(posts, writtenRow{Document: p.Post.Document, Texts: textCount(p.Post, p.Edits)})
	}
	return show("changes-confirm", "Write alt texts", "changes", struct {
		amount
		Posts []writtenRow
		Plan  string
	}{amountOf(c.plan.posts), posts, shown}), nil
}

// writtenRow is a document with the number of alt texts it gets or got.
type writtenRow struct {
	Record   int64
	Document library.Document
	Texts    int
	Reason   string
}

// outcome is how a run ended, as its page shows it.
type outcome struct {
	// Back is the page to go to if nothing was written because the plan had changed.
	Back                               string
	Undoes                             int64
	Written, Left, Unknown, NotReached []writtenRow
	Done                               amount
	Stopped                            bool
	// Problem is what the run stopped at, and NotRefreshed why the index is not up to date.
	Problem, NotRefreshed string
}

// startWrite writes the plan that was confirmed, if it is still the plan.
func (s *Server) startWrite(r *http.Request) (answer, error) {
	idx, _, err := s.library(r)
	if err != nil {
		return answer{}, err
	}
	if err := s.jobs.busy(); err != nil {
		return answer{}, err
	}
	c, confirmed := s.changing(), r.PostForm.Get("plan")
	writer, err := s.cfg.Editor(c.options.Cards)
	if err != nil {
		return answer{}, err
	}
	src, err := s.cfg.Connect()
	if err != nil {
		return answer{}, err
	}
	return goTo(writes.path()), s.jobs.start(writes, func(ctx context.Context, update func(func(*status))) error {
		s.remember(func(c *changing) { c.outcome = nil })
		fresh, err := s.makePlan(ctx, idx, writer, c.options, nil)
		if err != nil {
			return s.nothingWritten(err, 0)
		}
		now, err := fingerprint(fresh.posts)
		if err != nil {
			return s.nothingWritten(err, 0)
		}
		if now != confirmed || len(withEdits(fresh.posts)) == 0 {
			told := &notice{at: s.cfg.Now()}
			if c.plan != nil {
				told.differs = differing(c.plan.posts, fresh.posts)
			}
			s.remember(func(c *changing) { c.plan, c.notice, c.outcome = fresh, told, &outcome{Back: planning.path()} })
			return nil
		}
		return s.apply(ctx, idx, src, writer, fresh.posts, 0, update)
	}, s.reason)
}

// differing names the documents for which two plans would not write the same.
func differing(before, now []change.PostPlan) []string {
	type post struct {
		title string
		plan  string
	}
	index := func(plans []change.PostPlan) map[library.Ref]post {
		out := map[library.Ref]post{}
		for _, p := range withEdits(plans) {
			print, _ := fingerprint([]change.PostPlan{p}) // the same plans gave one just before
			out[p.Post.Ref()] = post{p.Post.Title, print}
		}
		return out
	}
	was, is := index(before), index(now)
	var out []string
	for ref, p := range was {
		if is[ref].plan != p.plan {
			out = append(out, p.title)
		}
	}
	for ref, p := range is {
		if _, known := was[ref]; !known {
			out = append(out, p.title)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// nothingWritten records a run that ended before its first write.
func (s *Server) nothingWritten(err error, undoes int64) error {
	o := outcome{Undoes: undoes, Stopped: errors.Is(err, context.Canceled)}
	if !o.Stopped {
		o.Problem = s.reason(err)
	}
	s.remember(func(c *changing) { c.outcome = &o })
	return err
}

// apply makes the changes, and brings the suggestions and the index up to date after them.
func (s *Server) apply(ctx context.Context, idx Index, src library.Source, writer change.Writer, plans []change.PostPlan, undoes int64, update func(func(*status))) error {
	res, err := change.Run{
		Writer: writer, History: idx, Now: s.cfg.Now,
		Progress: func(n, of int, p change.PostPlan) {
			update(func(st *status) {
				st.last = s.cfg.Now()
				if n == 1 {
					st.first = st.last
				}
				st.Done, st.Total, st.File = n-1, of, p.Post.Title
			})
		},
	}.Apply(ctx, plans)
	update(func(st *status) { st.Done, st.File = st.Total-len(res.NotReached), "" })

	o := outcome{Undoes: undoes, Stopped: errors.Is(err, context.Canceled)}
	for _, w := range res.Written {
		n := textCount(w.Post, w.Edits)
		o.Written = append(o.Written, writtenRow{Record: w.Record, Document: w.Document, Texts: n})
		o.Done.add(w.Document, n)
	}
	for _, w := range res.Unknown {
		o.Unknown = append(o.Unknown, writtenRow{Record: w.Record, Document: w.Document, Texts: textCount(w.Post, w.Edits)})
	}
	for _, l := range res.Left {
		o.Left = append(o.Left, writtenRow{Document: l.Document, Texts: textCount(l.Post, l.Edits), Reason: l.Reason})
	}
	for _, p := range res.NotReached {
		o.NotReached = append(o.NotReached, writtenRow{Document: p.Post.Document, Texts: textCount(p.Post, p.Edits)})
	}
	var reopenErr error
	if undoes != 0 {
		reopenErr = writing.Reopen(ctx, idx, undoes, res)
	}
	if !o.Stopped {
		if all := errors.Join(err, reopenErr); all != nil {
			o.Problem = s.reason(all)
		}
	}
	// Kept before the refresh, so that the outcome is known whatever happens there. What was
	// allowed was allowed for this run.
	s.remember(func(c *changing) { c.outcome, c.plan, c.options = &o, nil, options{} })
	if refreshErr := s.refreshAfter(ctx, src, idx, res); refreshErr != nil {
		told := o
		told.NotRefreshed = s.reason(refreshErr)
		s.remember(func(c *changing) { c.outcome = &told })
	}
	return cmp.Or(err, reopenErr)
}

// refreshAfter brings the index up to date. A stop is for the writes, so this goes on after one.
// If the whole program ends, it gets a short time: without it, the next plan would take the posts
// that were written for posts that somebody edited.
func (s *Server) refreshAfter(ctx context.Context, src library.Source, idx Index, res change.Result) error {
	err := writing.Refresh(s.jobs.ctx, src, idx, s.cfg.Now(), res)
	if err == nil || s.jobs.ctx.Err() == nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), lastRefreshTimeout)
	defer cancel()
	return writing.Refresh(ctx, src, idx, s.cfg.Now(), res)
}

func (s *Server) writePage(*http.Request) (answer, error) {
	d := struct {
		Work    *status
		Outcome *outcome
	}{}
	if last, ok := s.jobs.last(writes); ok && last.Running() {
		d.Work = &last
	} else if d.Outcome = s.changing().outcome; d.Outcome != nil && d.Outcome.Back != "" {
		return goTo(d.Outcome.Back), nil
	}
	return show("changes-run", "Writing alt texts", "changes", d), nil
}

// record returns a write by the number in the address of a page.
func (s *Server) record(r *http.Request, idx Index) (change.Record, []change.Record, error) {
	records, err := idx.Records(r.Context())
	if err != nil {
		return change.Record{}, nil, err
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	n := slices.IndexFunc(records, func(rec change.Record) bool { return rec.ID == id })
	if err != nil || n < 0 {
		return change.Record{}, nil, notFound("There is no such write.")
	}
	return records[n], records, nil
}

type historyRow struct {
	change.Record
	change.Undone
	// Now is set while the write is being made, so that its outcome cannot be known yet.
	Now bool
	// Undoable is set if something of the write can still be taken back.
	Undoable bool
}

func (s *Server) historyPage(r *http.Request) (answer, error) {
	idx, _, err := s.library(r)
	if err != nil {
		return answer{}, err
	}
	records, err := idx.Records(r.Context())
	if err != nil {
		return answer{}, err
	}
	undone := change.TakenBack(records)
	work, ok := s.jobs.current()
	writingNow := ok && work.Running() && work.Kind == writes && !work.first.IsZero()
	var rows []historyRow
	for _, rec := range slices.Backward(records) {
		u := undone[rec.ID]
		now := rec.State == change.Started && writingNow && !rec.At.Before(work.first)
		rows = append(rows, historyRow{rec, u, now, !now && s.cfg.Editor != nil && rec.State != change.Failed && (u.By == 0 || u.Partly)})
	}
	return show("history", "History", "history", paginate(r, "page", rows)), nil
}

// copyPage shows a post as it was before a write. It is plain text, so that nothing in it runs.
func (s *Server) copyPage(w http.ResponseWriter, r *http.Request) {
	copied, err := func() ([]byte, error) {
		idx, _, err := s.library(r)
		if err != nil {
			return nil, err
		}
		rec, _, err := s.record(r, idx)
		if err != nil {
			return nil, err
		}
		return idx.Copy(r.Context(), rec.ID)
	}()
	if err != nil {
		s.render(w, r, s.failure(r, err))
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = w.Write(copied) // a browser that has gone is no failure
}

func undoPath(id int64) string { return "/history/" + strconv.FormatInt(id, 10) + "/undo" }

func (s *Server) undoPage(r *http.Request) (answer, error) {
	idx, _, err := s.library(r)
	if err != nil {
		return answer{}, err
	}
	rec, _, err := s.record(r, idx)
	if err != nil {
		return answer{}, err
	}
	p, _, err := writing.PlanUndo(r.Context(), idx, s.cfg.Planner, rec.ID)
	if err != nil {
		return answer{}, err
	}
	shown, err := fingerprint([]change.PostPlan{p})
	if err != nil {
		return answer{}, err
	}
	d := struct {
		change.Record
		Rows, Stay []textRow
		Texts      int
		Plan       string
		Changed    bool
	}{Record: rec, Rows: s.editRows(p, nil), Texts: textCount(p.Post, p.Edits), Plan: shown, Changed: r.URL.Query().Get("changed") != ""}
	for _, l := range p.Left {
		d.Stay = append(d.Stay, textRow{Document: p.Post.Document, Picture: s.picture(l.Use.URL, "", true), Image: l.Use.URL, Role: l.Use.Role, Old: l.Use.Alt, Reason: l.Reason})
	}
	return show("undo", fmt.Sprintf("Undo write %d", rec.ID), "history", d), nil
}

// startUndo takes a write back, if that still means what the page showed.
func (s *Server) startUndo(r *http.Request) (answer, error) {
	idx, _, err := s.library(r)
	if err != nil {
		return answer{}, err
	}
	if err := s.jobs.busy(); err != nil {
		return answer{}, err
	}
	rec, _, err := s.record(r, idx)
	if err != nil {
		return answer{}, err
	}
	src, err := s.cfg.Connect()
	if err != nil {
		return answer{}, err
	}
	confirmed := r.PostForm.Get("plan")
	return goTo(writes.path()), s.jobs.start(writes, func(ctx context.Context, update func(func(*status))) error {
		s.remember(func(c *changing) { c.outcome = nil })
		p, writer, err := writing.PlanUndo(ctx, idx, s.cfg.Editor, rec.ID)
		if err != nil {
			return s.nothingWritten(err, rec.ID)
		}
		now, err := fingerprint([]change.PostPlan{p})
		if err != nil {
			return s.nothingWritten(err, rec.ID)
		}
		if now != confirmed || len(p.Edits) == 0 {
			s.remember(func(c *changing) { c.outcome = &outcome{Back: undoPath(rec.ID) + "?changed=1"} })
			return nil
		}
		return s.apply(ctx, idx, src, writer, []change.PostPlan{p}, rec.ID, update)
	}, s.reason)
}
