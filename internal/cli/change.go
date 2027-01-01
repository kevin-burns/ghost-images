package cli

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/kevin-burns/ghost-images/internal/audit"
	"github.com/kevin-burns/ghost-images/internal/change"
	"github.com/kevin-burns/ghost-images/internal/library"
	"github.com/kevin-burns/ghost-images/internal/suggest"
)

// wishes are the accepted texts for every use that the audit reports in their place. A place can
// hold several uses.
func wishes(ctx context.Context, idx Index) ([]change.Wish, error) {
	report, err := audit.AltTextIn(ctx, idx)
	if err != nil {
		return nil, err
	}
	items, err := suggest.List(ctx, idx, report.Findings)
	if err != nil {
		return nil, err
	}
	accepted := map[suggest.Place]string{}
	for _, i := range items {
		if i.State == suggest.Accepted {
			accepted[i.Place] = i.Text
		}
	}
	var out []change.Wish
	for _, f := range report.Findings {
		if text, ok := accepted[suggest.PlaceOf(f.Placement)]; ok {
			out = append(out, change.Wish{Placement: f.Placement, Text: text})
		}
	}
	return out, nil
}

func (a App) plan(ctx context.Context, args []string) error {
	flags := flag.NewFlagSet("plan", flag.ContinueOnError)
	replace := flags.Bool("replace", false, "")
	cards := flags.Bool("cards", false, "")
	asJSON := flags.Bool("json", false, "")
	if _, done, err := a.parse(flags, args); done || err != nil {
		return err
	}
	reader, err := a.Planner(*cards)
	if err != nil {
		return err
	}
	return a.ask(ctx, func(idx Index, cov library.Coverage) error {
		want, err := wishes(ctx, idx)
		if err != nil {
			return err
		}
		plans, err := change.Plan(ctx, reader, want, *replace)
		if err != nil {
			return err
		}
		if *asJSON {
			return a.json(struct {
				Coverage coverageJSON `json:"coverage"`
				Posts    []postJSON   `json:"posts"`
				LeftOut  []leftJSON   `json:"left_out"`
			}{toJSON(cov), toPostsJSON(plans), planLeftJSON(plans)})
		}
		var b strings.Builder
		writePlan(&b, plans, *cards)
		alts, posts := count(plans)
		switch {
		case len(want) == 0:
			b.WriteString("No accepted suggestion is waiting. Review them with: ghost-images suggestions\n")
		case alts == 0:
			b.WriteString("Nothing to change.\n")
		default:
			command := "ghost-images apply"
			if *replace {
				command += " --replace"
			}
			if *cards {
				command += " --cards"
			}
			fmt.Fprintf(&b, "%s in %s to change. Nothing was changed. To change them: %s\n", altTexts(alts), postCount(posts), command)
		}
		return a.print(b.String())
	})
}

// writeOptions are the flags of a command that writes.
type writeOptions struct{ yes, json, cards bool }

// writes checks the flags and the lock, before anything else is done.
func (a App) writes(o writeOptions) (change.Writer, library.Source, error) {
	if o.json && !o.yes {
		return nil, nil, mistake{errors.New("--json cannot ask a question, so it needs --yes")}
	}
	writer, err := a.Editor(o.cards)
	if err != nil {
		return nil, nil, err
	}
	src, err := a.Connect()
	if err != nil {
		return nil, nil, err
	}
	return writer, src, nil
}

func (a App) apply(ctx context.Context, args []string) error {
	flags := flag.NewFlagSet("apply", flag.ContinueOnError)
	replace := flags.Bool("replace", false, "")
	cards := flags.Bool("cards", false, "")
	yes := flags.Bool("yes", false, "")
	asJSON := flags.Bool("json", false, "")
	if _, done, err := a.parse(flags, args); done || err != nil {
		return err
	}
	o := writeOptions{*yes, *asJSON, *cards}
	writer, src, err := a.writes(o)
	if err != nil {
		return err
	}
	return a.ask(ctx, func(idx Index, _ library.Coverage) error {
		want, err := wishes(ctx, idx)
		if err != nil {
			return err
		}
		plans, err := change.Plan(ctx, writer, want, *replace)
		if err != nil {
			return err
		}
		return a.write(ctx, idx, src, writer, plans, o, nil)
	})
}

func (a App) undo(ctx context.Context, args []string) error {
	flags := flag.NewFlagSet("undo", flag.ContinueOnError)
	yes := flags.Bool("yes", false, "")
	asJSON := flags.Bool("json", false, "")
	got, done, err := a.parse(flags, args, "the number of a write")
	if done || err != nil {
		return err
	}
	id, err := writeNumber(got[0])
	if err != nil {
		return err
	}
	// The lock is checked now. Whether cards may change is what the write's record says.
	o := writeOptions{yes: *yes, json: *asJSON}
	writer, src, err := a.writes(o)
	if err != nil {
		return err
	}
	return a.ask(ctx, func(idx Index, _ library.Coverage) error {
		records, err := idx.Records(ctx)
		if err != nil {
			return err
		}
		if i := slices.IndexFunc(records, func(r change.Record) bool { return r.ID == id }); i >= 0 && records[i].Cards {
			o.cards = true
			if writer, err = a.Editor(true); err != nil {
				return err
			}
		}
		p, err := change.PlanUndo(ctx, writer, change.Record{ID: id}, records)
		if err != nil {
			return err
		}
		wasUndo := slices.ContainsFunc(records, func(r change.Record) bool { return r.ID == id && r.Undoes != 0 })
		return a.write(ctx, idx, src, writer, []change.PostPlan{p}, o, func(res change.Result) error {
			// Taking back an undo brings the accepted texts back, so there is nothing to review.
			if wasUndo {
				return nil
			}
			// Also where the outcome is not known: the text may be gone from the site.
			var back []suggest.Place
			for _, w := range slices.Concat(res.Written, res.Unknown) {
				for _, e := range w.Edits {
					back = append(back, suggest.Place{Document: w.Document.Ref(), Image: e.Image, Role: e.Role})
				}
			}
			return suggest.Reopen(context.WithoutCancel(ctx), idx, back)
		})
	})
}

// write shows the plans, asks, makes the changes, reports them and refreshes the index. after,
// if set, is given what was done.
func (a App) write(ctx context.Context, idx Index, src library.Source, writer change.Writer, plans []change.PostPlan, o writeOptions, after func(change.Result) error) error {
	alts, posts := count(plans)
	if !o.json {
		var b strings.Builder
		writePlan(&b, plans, o.cards)
		if alts == 0 {
			b.WriteString("Nothing to change.\n")
		}
		if err := a.print(b.String()); err != nil {
			return err
		}
	}
	if alts > 0 && !o.yes {
		if err := a.confirm(ctx, fmt.Sprintf("Change %s in %s on %s?", altTexts(alts), postCount(posts), clean(src.Site()))); err != nil {
			return err
		}
	}

	res, err := change.Run{
		Writer: writer, History: idx, Now: a.Now,
		Progress: func(n, of int, p change.PostPlan) {
			_, _ = fmt.Fprintf(a.Stderr, "%d of %d: %s\n", n, of, title(p.Post.Document))
		},
	}.Apply(ctx, plans)

	var afterErr, printErr error
	if after != nil && len(res.Written)+len(res.Unknown) > 0 {
		afterErr = after(res)
	}
	switch {
	case o.json:
		printErr = a.json(toResultJSON(plans, res))
	case alts > 0:
		printErr = a.print(resultText(res))
	}
	err = errors.Join(err, afterErr, printErr)

	if len(res.Written) == 0 && len(res.Unknown) == 0 {
		return err
	}
	var written []library.Ref
	for _, w := range slices.Concat(res.Written, res.Unknown) {
		written = append(written, w.Document.Ref())
	}
	_, refreshErr := library.Refresh(ctx, src, idx, false, a.Now(), written...)
	switch {
	case refreshErr == nil:
		return err
	case err != nil:
		return fmt.Errorf("%w; the index could not be refreshed either, so run: ghost-images refresh (%w)", err, refreshErr)
	case len(res.Unknown) > 0:
		return fmt.Errorf("the index could not be refreshed, so run: ghost-images refresh (%w)", refreshErr)
	}
	return fmt.Errorf("the changes were made, but the index could not be refreshed, so run: ghost-images refresh (%w)", refreshErr)
}

// confirm returns nil only for a yes. Reading waits in its own goroutine, so that Ctrl-C, which
// cancels ctx, ends the command.
func (a App) confirm(ctx context.Context, question string) error {
	if _, err := fmt.Fprintf(a.Stderr, "%s [y/N] ", question); err != nil {
		return err
	}
	answer := make(chan string, 1)
	go func() {
		line, _ := bufio.NewReader(a.Stdin).ReadString('\n') // what was read counts, also at the end
		answer <- line
	}()
	select {
	case <-ctx.Done():
	case line := <-answer:
		if !strings.HasSuffix(line, "\n") {
			_, _ = fmt.Fprintln(a.Stderr)
		}
		if s := strings.ToLower(strings.TrimSpace(line)); ctx.Err() == nil && (s == "y" || s == "yes") {
			return nil
		}
	}
	return errors.New("not confirmed, so nothing was changed")
}

func writeNumber(s string) (int64, error) {
	id, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return 0, mistake{fmt.Errorf("%q is not the number of a write", s)}
	}
	return id, nil
}

func (a App) history(ctx context.Context, args []string) error {
	flags := flag.NewFlagSet("history", flag.ContinueOnError)
	asJSON := flags.Bool("json", false, "")
	got, done, err := a.parseAny(flags, args)
	if done || err != nil {
		return err
	}
	if len(got) > 0 {
		if got[0] != "copy" || len(got) != 2 {
			return mistake{errors.New("history takes nothing, or: history copy <n>")}
		}
		id, err := writeNumber(got[1])
		if err != nil {
			return err
		}
		return a.ask(ctx, func(idx Index, _ library.Coverage) error {
			copied, err := idx.Copy(ctx, id)
			if err != nil {
				return err
			}
			_, err = a.Stdout.Write(copied)
			return err
		})
	}
	return a.ask(ctx, func(idx Index, _ library.Coverage) error {
		records, err := idx.Records(ctx)
		if err != nil {
			return err
		}
		undone := change.TakenBack(records)
		slices.Reverse(records)
		if *asJSON {
			out := []recordJSON{}
			for _, r := range records {
				out = append(out, recordJSON{r.ID, r.At, toChangedJSON(r.Document), r.Places, string(r.State), r.Undoes, undone[r.ID].By, undone[r.ID].Partly})
			}
			return a.json(struct {
				Writes []recordJSON `json:"writes"`
			}{out})
		}
		var b strings.Builder
		for _, r := range records {
			state := string(r.State)
			if r.State == change.Started {
				state = "outcome not known"
			}
			if r.Undoes != 0 {
				state += fmt.Sprintf(", undoes %d", r.Undoes)
			}
			switch u := undone[r.ID]; {
			case u.Partly:
				state += fmt.Sprintf(", partly undone by %d", u.By)
			case u.By != 0:
				state += fmt.Sprintf(", undone by %d", u.By)
			}
			fmt.Fprintf(&b, "%d  %s  %s\n   %s, %s\n", r.ID, r.At.Local().Format("2006-01-02 15:04"), title(r.Document), altTexts(r.Places), state)
		}
		if len(records) == 0 {
			b.WriteString("Nothing has been written to your site.\n")
		}
		return a.print(b.String())
	})
}

// altCount counts the alt texts that the edits change in a post.
func altCount(post change.Post, edits []change.Edit) int {
	n := 0
	for _, e := range edits {
		all, _ := post.Places(e)
		n += all
	}
	return n
}

// placesNote says where an edit changes more than one alt text, or one in a card.
func placesNote(post change.Post, e change.Edit) string {
	switch all, inCards := post.Places(e); {
	case all > 1 && inCards > 0:
		return fmt.Sprintf(" (%d places, %d in a card)", all, inCards)
	case all > 1:
		return fmt.Sprintf(" (%d places)", all)
	case inCards > 0:
		return " (in a card)"
	}
	return ""
}

// count returns the number of alt texts to change, and of the posts that hold them.
func count(plans []change.PostPlan) (alts, posts int) {
	for _, p := range plans {
		if len(p.Edits) > 0 {
			alts += altCount(p.Post, p.Edits)
			posts++
		}
	}
	return alts, posts
}

func altTexts(n int) string {
	if n == 1 {
		return "1 alt text"
	}
	return fmt.Sprintf("%d alt texts", n)
}

func postCount(n int) string {
	if n == 1 {
		return "1 post"
	}
	return fmt.Sprintf("%d posts", n)
}

// writePlan prints the edits of each post, then what is left as it is. Images in cards are a
// warning of their own.
func writePlan(b *strings.Builder, plans []change.PostPlan, cards bool) {
	for _, p := range plans {
		if len(p.Edits) == 0 {
			continue
		}
		fmt.Fprintf(b, "%s\n", title(p.Post.Document))
		for _, e := range p.Edits {
			fmt.Fprintf(b, "  %s, %s%s\n", roleName(e.Role), fileName(e.Image), placesNote(p.Post, e))
			if e.Old != "" {
				fmt.Fprintf(b, "    old: %s\n", clean(e.Old))
			}
			if e.New == "" {
				b.WriteString("    new: no alt text\n")
			} else {
				fmt.Fprintf(b, "    new: %s\n", clean(e.New))
			}
		}
		b.WriteString("\n")
	}

	var left, inCard strings.Builder
	n := 0
	for _, p := range plans {
		for _, l := range p.Left {
			if l.InCard {
				n++
				fmt.Fprintf(&inCard, "  %s: %s, %s", title(p.Post.Document), roleName(l.Use.Role), fileName(l.Use.URL))
				// With permission, why differs from the general warning above the list.
				if cards {
					fmt.Fprintf(&inCard, ": %s", clean(l.Reason))
				}
				inCard.WriteString("\n")
				continue
			}
			fmt.Fprintf(&left, "  %s: %s, %s: %s\n", title(p.Post.Document), roleName(l.Use.Role), fileName(l.Use.URL), clean(l.Reason))
		}
	}
	if left.Len() > 0 {
		fmt.Fprintf(b, "Left out:\n%s\n", left.String())
	}
	if n == 0 {
		return
	}
	images := "1 image in an HTML or Markdown card is"
	if n > 1 {
		images = fmt.Sprintf("%d images in HTML or Markdown cards are", n)
	}
	why := ""
	if !cards {
		why = "Changing an alt text there means changing text inside your post.\n--cards allows it, and changes only the alt text.\n"
	}
	fmt.Fprintf(b, "WARNING: %s left alone.\n%s%s\n", images, why, inCard.String())
}

func fileName(imageURL string) string { return clean(library.FileName(imageURL)) }

// resultText says what a run did. What the plan left out has been printed before.
func resultText(res change.Result) string {
	var b strings.Builder
	line := func(d library.Document, post change.Post, edits []change.Edit) string {
		return fmt.Sprintf("%s, %s", title(d), altTexts(altCount(post, edits)))
	}
	switch {
	case len(res.Written) > 0:
		b.WriteString("Written:\n")
		for _, w := range res.Written {
			fmt.Fprintf(&b, "  write %d: %s\n", w.Record, line(w.Document, w.Post, w.Edits))
		}
		b.WriteString("To take a write back: ghost-images undo <n>\n")
	case len(res.Unknown) == 0:
		b.WriteString("Nothing was written.\n")
	}
	if len(res.Left) > 0 {
		b.WriteString("Left out:\n")
		for _, s := range res.Left {
			fmt.Fprintf(&b, "  %s: %s\n", line(s.Document, s.Post, s.Edits), clean(s.Reason))
		}
	}
	if len(res.Unknown) > 0 {
		b.WriteString("Outcome not known, so look at the post:\n")
		for _, w := range res.Unknown {
			fmt.Fprintf(&b, "  write %d: %s. The copy from before: ghost-images history copy %d\n", w.Record, line(w.Document, w.Post, w.Edits), w.Record)
		}
	}
	if len(res.NotReached) > 0 {
		b.WriteString("Not reached:\n")
		for _, p := range res.NotReached {
			fmt.Fprintf(&b, "  %s\n", line(p.Post.Document, p.Post, p.Edits))
		}
	}
	return b.String()
}

// changedJSON is a document in the answers about changes. They have no time of change.
type changedJSON struct {
	ID     string `json:"id"`
	Kind   string `json:"kind"`
	Title  string `json:"title"`
	URL    string `json:"url"`
	Status string `json:"status"`
}

func toChangedJSON(d library.Document) changedJSON {
	return changedJSON{d.ID, string(d.Kind), d.Title, d.URL, d.Status}
}

type editJSON struct {
	Image string `json:"image"`
	Role  string `json:"role"`
	Old   string `json:"old"`
	New   string `json:"new"`
	// Places is how many alt texts the edit changes, and InCards how many of them are in cards.
	Places  int `json:"places"`
	InCards int `json:"in_cards"`
}

func toEditsJSON(post change.Post, edits []change.Edit) []editJSON {
	out := []editJSON{}
	for _, e := range edits {
		all, inCards := post.Places(e)
		out = append(out, editJSON{e.Image, string(e.Role), e.Old, e.New, all, inCards})
	}
	return out
}

type postJSON struct {
	Document changedJSON `json:"document"`
	Edits    []editJSON  `json:"edits"`
}

// toPostsJSON lists the posts that have edits.
func toPostsJSON(plans []change.PostPlan) []postJSON {
	out := []postJSON{}
	for _, p := range plans {
		if len(p.Edits) > 0 {
			out = append(out, postJSON{toChangedJSON(p.Post.Document), toEditsJSON(p.Post, p.Edits)})
		}
	}
	return out
}

type leftJSON struct {
	Document changedJSON `json:"document"`
	Image    string      `json:"image"`
	Role     string      `json:"role"`
	Alt      string      `json:"alt"`
	Reason   string      `json:"reason"`
	// InCard is set if the image is left alone because it is in an HTML or Markdown card.
	InCard bool `json:"in_card"`
}

func planLeftJSON(plans []change.PostPlan) []leftJSON {
	out := []leftJSON{}
	for _, p := range plans {
		for _, l := range p.Left {
			out = append(out, leftJSON{toChangedJSON(p.Post.Document), l.Use.URL, string(l.Use.Role), l.Use.Alt, l.Reason, l.InCard})
		}
	}
	return out
}

type writtenJSON struct {
	Record   int64       `json:"record"`
	Document changedJSON `json:"document"`
	Edits    []editJSON  `json:"edits"`
}

func toWrittenJSON(written []change.Written) []writtenJSON {
	out := []writtenJSON{}
	for _, w := range written {
		out = append(out, writtenJSON{w.Record, toChangedJSON(w.Document), toEditsJSON(w.Post, w.Edits)})
	}
	return out
}

type resultJSON struct {
	Written    []writtenJSON `json:"written"`
	LeftOut    []leftJSON    `json:"left_out"`
	Unknown    []writtenJSON `json:"unknown"`
	NotReached []postJSON    `json:"not_reached"`
}

// toResultJSON puts what the plan left out and what the run left out in one list.
func toResultJSON(plans []change.PostPlan, res change.Result) resultJSON {
	left := planLeftJSON(plans)
	for _, s := range res.Left {
		for _, e := range s.Edits {
			left = append(left, leftJSON{toChangedJSON(s.Document), e.Image, string(e.Role), e.Old, s.Reason, false})
		}
	}
	return resultJSON{toWrittenJSON(res.Written), left, toWrittenJSON(res.Unknown), toPostsJSON(res.NotReached)}
}

type recordJSON struct {
	Record   int64       `json:"record"`
	At       time.Time   `json:"at"`
	Document changedJSON `json:"document"`
	AltTexts int         `json:"alt_texts"`
	State    string      `json:"state"`
	Undoes   int64       `json:"undoes,omitempty"`
	UndoneBy int64       `json:"undone_by,omitempty"`
	// PartlyUndone is set if some of what UndoneBy took back from is still in place.
	PartlyUndone bool `json:"partly_undone,omitempty"`
}
