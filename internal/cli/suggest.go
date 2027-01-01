package cli

import (
	"cmp"
	"context"
	"errors"
	"flag"
	"fmt"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/kevin-burns/ghost-images/internal/audit"
	"github.com/kevin-burns/ghost-images/internal/library"
	"github.com/kevin-burns/ghost-images/internal/suggest"
)

// Model is a model that also says who receives what it is sent, or "" if that stays on this
// computer.
type Model interface {
	suggest.Model
	Where() string
}

// modelSetting is where the index keeps the chosen model.
const modelSetting = "model"

// altFindings is the alt-text audit of the index.
func altFindings(ctx context.Context, idx Index) (audit.AltTextReport, error) {
	uses, err := idx.AllUses(ctx)
	if err != nil {
		return audit.AltTextReport{}, err
	}
	images, err := idx.Images(ctx)
	if err != nil {
		return audit.AltTextReport{}, err
	}
	return audit.AltText(uses, images), nil
}

func (a App) suggest(ctx context.Context, args []string) error {
	flags := flag.NewFlagSet("suggest", flag.ContinueOnError)
	chosen := flags.String("model", "", "")
	drafts := flags.Bool("drafts", false, "")
	limit := flags.Int("limit", 0, "")
	asJSON := flags.Bool("json", false, "")
	if _, done, err := a.parse(flags, args); done || err != nil {
		return err
	}
	if *limit < 0 {
		return mistake{errors.New("--limit cannot be negative")}
	}
	if *chosen != "" {
		if _, _, err := suggest.ParseModel(*chosen); err != nil {
			return mistake{err}
		}
	}
	return a.ask(ctx, func(idx Index, _ library.Coverage) error {
		stored, err := idx.Setting(ctx, modelSetting)
		if err != nil {
			return err
		}
		name := cmp.Or(*chosen, stored)
		if name == "" {
			return errors.New("choose a model first, for example: ghost-images suggest --model ollama/gemma4:12b-mlx")
		}
		provider, modelName, err := suggest.ParseModel(name)
		if err != nil {
			return err
		}
		src, err := a.Connect()
		if err != nil {
			return err
		}
		model, err := a.Model(ctx, provider, modelName)
		if err != nil {
			return err
		}
		if name != stored {
			if err := idx.SetSetting(ctx, modelSetting, name); err != nil {
				return err
			}
		}
		report, err := altFindings(ctx, idx)
		if err != nil {
			return err
		}
		told := false
		res, err := suggest.Run{
			Source: src, Files: a.Images, Model: model, Store: idx, Now: a.Now,
			Progress: func(n, of int, p library.Placement) {
				if !told && model.Where() != "" {
					what := "Images and the text around them"
					if *drafts {
						what += ", drafts included,"
					}
					_, _ = fmt.Fprintf(a.Stderr, "%s are sent to %s.\n", what, clean(model.Where()))
				}
				told = true
				_, _ = fmt.Fprintf(a.Stderr, "%d of %d: %s\n", n, of, clean(library.FileName(p.Use.URL)))
			},
		}.Do(ctx, suggest.Request{Findings: report.Findings, Drafts: *drafts, Limit: *limit})
		if err != nil {
			return err
		}
		if err := a.printRun(res, name, *asJSON); err != nil {
			return err
		}
		if res.Stopped {
			return errors.New("several places in a row failed, so the rest was not tried")
		}
		if len(res.Added) == 0 && len(res.Failures) > 0 {
			return errors.New("the model gave no usable answer")
		}
		return nil
	})
}

func (a App) printRun(res suggest.Result, model string, asJSON bool) error {
	if asJSON {
		type failure struct {
			Error string  `json:"error"`
			Use   useJSON `json:"use"`
		}
		failures := []failure{}
		for _, f := range res.Failures {
			failures = append(failures, failure{f.Err.Error(), toUseJSON(f.Placement)})
		}
		return a.json(struct {
			Model         string    `json:"model"`
			Added         int       `json:"added"`
			DraftsLeftOut int       `json:"drafts_left_out"`
			Failures      []failure `json:"failures"`
		}{model, len(res.Added), res.Drafts, failures})
	}
	var b strings.Builder
	for _, f := range res.Failures {
		fmt.Fprintf(&b, "No suggestion for %s in %s: %s\n", clean(library.FileName(f.Placement.Use.URL)), title(f.Placement.Document), clean(f.Err.Error()))
	}
	added := "1 new suggestion"
	if len(res.Added) != 1 {
		added = fmt.Sprintf("%d new suggestions", len(res.Added))
	}
	fmt.Fprintf(&b, "%s from %s. Review them with: ghost-images suggestions\n", added, clean(model))
	if res.Drafts > 0 {
		fmt.Fprintf(&b, "%s in drafts left out. Add --drafts to include them.\n", places(res.Drafts))
	}
	return a.print(b.String())
}

func (a App) suggestions(ctx context.Context, args []string) error {
	flags := flag.NewFlagSet("suggestions", flag.ContinueOnError)
	asJSON := flags.Bool("json", false, "")
	got, done, err := a.parseAny(flags, args)
	if done || err != nil {
		return err
	}
	action, ids, text := "", []int64{}, ""
	if len(got) > 0 {
		action, got = got[0], got[1:]
		switch action {
		case "accept", "reject":
		case "edit":
			if len(got) != 2 {
				return mistake{errors.New(`suggestions edit needs a number and a text in quotes`)}
			}
			got, text = got[:1], strings.Join(strings.Fields(clean(got[1])), " ")
		default:
			return mistake{fmt.Errorf("unknown action %q; try accept, reject or edit", action)}
		}
		if len(got) == 0 {
			return mistake{fmt.Errorf("suggestions %s needs a number", action)}
		}
		for _, s := range got {
			id, err := strconv.ParseInt(s, 10, 64)
			if err != nil {
				return mistake{fmt.Errorf("%q is not the number of a suggestion", s)}
			}
			ids = append(ids, id)
		}
	}
	return a.ask(ctx, func(idx Index, cov library.Coverage) error {
		report, err := altFindings(ctx, idx)
		if err != nil {
			return err
		}
		items, err := suggest.List(ctx, idx, report.Findings)
		if err != nil {
			return err
		}
		if action != "" {
			if items, err = decide(ctx, idx, items, action, ids, text); err != nil {
				return err
			}
		}
		if *asJSON {
			out := []suggestionJSON{}
			for _, i := range items {
				out = append(out, suggestionJSON{i.ID, string(i.State), i.Text, i.By, i.At, toUseJSON(i.Placement)})
			}
			return a.json(struct {
				Coverage    coverageJSON     `json:"coverage"`
				Suggestions []suggestionJSON `json:"suggestions"`
			}{toJSON(cov), out})
		}
		var b strings.Builder
		count := map[suggest.State]int{}
		for _, i := range items {
			count[i.State]++
			fmt.Fprintf(&b, "%d  %s, %s\n   %s, %s\n   %s\n   suggested by %s\n\n", i.ID, i.State, title(i.Placement.Document),
				roleName(i.Role), clean(path.Base(i.Image)), clean(i.Text), clean(i.By))
		}
		if action == "" {
			fmt.Fprintf(&b, "%d open, %d accepted, %d rejected. Nothing is changed on your site.\n", count[suggest.Open], count[suggest.Accepted], count[suggest.Rejected])
		}
		return a.print(b.String())
	})
}

// decide records the owner's decision and returns the suggestions it is about.
func decide(ctx context.Context, idx Index, items []suggest.Item, action string, ids []int64, text string) ([]suggest.Item, error) {
	byID := map[int64]suggest.Item{}
	for _, i := range items {
		byID[i.ID] = i
	}
	var chosen []suggest.Item
	var decisions []suggest.Suggestion
	for _, id := range ids {
		i, ok := byID[id]
		if !ok {
			return nil, fmt.Errorf("there is no suggestion %d", id)
		}
		switch action {
		case "accept":
			i.State = suggest.Accepted
		case "reject":
			i.State = suggest.Rejected
		case "edit":
			if err := suggest.Check(i.Placement.Use, text); err != nil {
				return nil, err
			}
			i.Text, i.By, i.State = text, "you", suggest.Accepted
		}
		chosen = append(chosen, i)
		decisions = append(decisions, i.Suggestion)
	}
	return chosen, idx.Decide(ctx, decisions)
}

type suggestionJSON struct {
	ID    int64     `json:"id"`
	State string    `json:"state"`
	Text  string    `json:"text"`
	By    string    `json:"by"`
	At    time.Time `json:"at"`
	Use   useJSON   `json:"use"`
}
