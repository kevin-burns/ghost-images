// Package cli turns command lines into calls on the library and prints the answers. It holds
// no rules about images, and it knows no adapter: main passes them in.
package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"path"
	"strings"
	"text/tabwriter"
	"time"
	"unicode"

	"github.com/kevin-burns/altsheet/internal/audit"
	"github.com/kevin-burns/altsheet/internal/change"
	"github.com/kevin-burns/altsheet/internal/library"
	"github.com/kevin-burns/altsheet/internal/suggest"
	"github.com/kevin-burns/altsheet/internal/version"
)

// Index is an open index that can also be asked questions.
type Index interface {
	library.Index
	Coverage(context.Context) (library.Coverage, error)
	WhereUsed(ctx context.Context, imageURL string) ([]library.Placement, error)
	AllUses(context.Context) ([]library.Placement, error)
	Search(ctx context.Context, words string) ([]library.Image, error)
	SetDecorative(ctx context.Context, imageURL string, on bool) error
	suggest.Store
	change.History
	Setting(ctx context.Context, name string) (string, error)
	SetSetting(ctx context.Context, name, value string) error
	Documents(context.Context) ([]library.Document, error)
	Close() error
}

// ErrNoIndex is returned by App.Open when there is no index and none may be created.
var ErrNoIndex = errors.New("no index for this site yet; run: altsheet refresh")

// App is what the commands need from the outside.
type App struct {
	// Connect returns the configured site.
	Connect func() (library.Source, error)
	// Open opens the configured site's index, and creates it only if create is set.
	Open func(ctx context.Context, create bool) (Index, error)
	// Upload maps the address of a resized copy to the address of the upload it was made from.
	Upload func(imageURL string) string
	// Storage names the storage an upload is in, or returns "" for any other image.
	Storage func(imageURL string) string
	// Checker finds out whether an image loads.
	Checker audit.Checker
	// Files reads image files.
	Files audit.Files
	// Images reads images to show to a model.
	Images suggest.Files
	// Model returns a model by provider and name.
	Model func(ctx context.Context, provider, name string) (suggest.LocatedModel, error)
	// Planner reads posts as they are stored, to plan a change. cards allows the alt text in
	// HTML and Markdown cards to change.
	Planner func(cards bool) (change.Reader, error)
	// Editor is like Planner, for a command that writes. It fails unless writing is allowed.
	Editor func(cards bool) (change.Writer, error)
	// Serve runs the web app on the given port, or a free one if it is 0, until ctx ends. It
	// calls ready once with the address to open. The app can change the site only if write is set.
	Serve func(ctx context.Context, port int, write bool, ready func(address string)) error
	Now   func() time.Time
	// Stdin is where the answer to a question is read.
	Stdin  io.Reader
	Stdout io.Writer
	Stderr io.Writer
}

const usage = `Altsheet builds a local library of the images on a Ghost site.

Usage:
  altsheet refresh [--full] [--json]       read the site and update the local index
  altsheet images [--unused] [--json]      list the images and how often each is used
  altsheet where-used <image> [--json]     list every place that uses an image
  altsheet search <words> [--json]         find images by file name, alt text and caption
  altsheet decorative [--undo] <image>...  mark images that need no alt text
  altsheet decorative [--json]             list the images marked as decorative
  altsheet suggest [--model <model>] [--drafts] [--limit <n>] [--json]
                                               ask a model for missing or weak alt texts
  altsheet suggestions [--json]            list the suggested alt texts
  altsheet suggestions accept <n>...       accept suggestions; reject <n>... rejects them
  altsheet suggestions edit <n> <text>     accept a suggestion with your own text
  altsheet plan [--replace] [--cards] [--json]
                                               show what apply would change
  altsheet apply [--replace] [--cards] [--yes] [--json]
                                               write the accepted alt texts to your site
  altsheet undo <n> [--yes] [--json]       take back one write
  altsheet history [--json]                list the writes
  altsheet history copy <n>                print the post as it was before a write
  altsheet audit alt-text [--json]         list images with missing or weak alt text
  altsheet audit social-cards [--json]     list posts whose shared link lacks its own image
  altsheet audit broken-images [--json]    ask for every image and list those that do not load
  altsheet audit external-images [--json]  list images that are on someone else's server
  altsheet audit duplicates [--json]       list images that were uploaded more than once
  altsheet serve [--port <n>] [--write]    start the web app and print its address; with
                                               --write it may write accepted alt texts
  altsheet version

<image> is an address, or a file name such as harbour.jpg.

Settings, from the environment:
  ALTSHEET_URL   the address of the site, for example https://blog.example
  ALTSHEET_KEY   a Content API key, an Admin API key or a staff access token;
                     needed by refresh, suggest, plan, apply and undo, and by
                     serve to read your site; plan, apply and undo cannot use a
                     Content API key
  ALTSHEET_WRITE  set it to 1 to allow apply and undo to change your site;
                     the web app needs serve --write instead
  ALTSHEET_OLLAMA_URL   the address of Ollama; http://127.0.0.1:11434 if not set
  MISTRAL_API_KEY, OPENAI_API_KEY, GEMINI_API_KEY, ANTHROPIC_API_KEY
                     the key for models of that provider; only the one you use

<model> is <provider>/<name>, and is remembered for this site. The providers are
ollama, mistral, openai, gemini and anthropic.
`

// mistake is an error in the command line, as opposed to a command that failed.
type mistake struct{ error }

// Run runs one command and returns the exit code: 0 for success, 1 if the command failed and
// 2 if the command line was wrong.
func (a App) Run(ctx context.Context, args []string) int {
	err := a.dispatch(ctx, args)
	if err == nil {
		return 0
	}
	// Joined errors come one to a line. They are read as one sentence.
	_, _ = fmt.Fprintf(a.Stderr, "altsheet: %s\n", clean(strings.ReplaceAll(err.Error(), "\n", "; ")))
	if _, ok := errors.AsType[mistake](err); ok {
		_, _ = fmt.Fprint(a.Stderr, "\n", usage)
		return 2
	}
	return 1
}

func (a App) dispatch(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return mistake{errors.New("no command given")}
	}
	switch name, rest := args[0], args[1:]; name {
	case "refresh":
		return a.refresh(ctx, rest)
	case "images":
		return a.images(ctx, rest)
	case "where-used":
		return a.whereUsed(ctx, rest)
	case "search":
		return a.search(ctx, rest)
	case "decorative":
		return a.decorative(ctx, rest)
	case "suggest":
		return a.suggest(ctx, rest)
	case "suggestions":
		return a.suggestions(ctx, rest)
	case "plan":
		return a.plan(ctx, rest)
	case "apply":
		return a.apply(ctx, rest)
	case "undo":
		return a.undo(ctx, rest)
	case "history":
		return a.history(ctx, rest)
	case "audit":
		return a.audit(ctx, rest)
	case "serve":
		return a.serve(ctx, rest)
	case "version", "--version":
		return a.print(version.Current().String())
	case "help", "--help", "-h":
		return a.print(usage)
	default:
		return mistake{fmt.Errorf("unknown command %q", name)}
	}
}

func (a App) print(s string) error {
	_, err := io.WriteString(a.Stdout, s)
	return err
}

// parse returns exactly want arguments. Otherwise it is like parseAny.
func (a App) parse(flags *flag.FlagSet, args []string, want ...string) (got []string, done bool, err error) {
	if got, done, err = a.parseAny(flags, args); done || err != nil {
		return nil, done, err
	}
	if len(got) > len(want) {
		return nil, false, mistake{fmt.Errorf("unexpected argument %q", got[len(want)])}
	}
	if len(got) < len(want) {
		return nil, false, mistake{fmt.Errorf("%s needs %s", flags.Name(), want[len(got)])}
	}
	return got, false, nil
}

// parseAny reads flags before and after the arguments. If help was asked for it prints it and
// returns done.
func (a App) parseAny(flags *flag.FlagSet, args []string) (got []string, done bool, err error) {
	flags.SetOutput(io.Discard)
	for {
		if err := flags.Parse(args); errors.Is(err, flag.ErrHelp) {
			return nil, true, a.print(usage)
		} else if err != nil {
			return nil, false, mistake{err}
		}
		if flags.NArg() == 0 {
			return got, false, nil
		}
		got, args = append(got, flags.Arg(0)), flags.Args()[1:]
	}
}

func (a App) refresh(ctx context.Context, args []string) (err error) {
	flags := flag.NewFlagSet("refresh", flag.ContinueOnError)
	full := flags.Bool("full", false, "")
	asJSON := flags.Bool("json", false, "")
	if _, done, err := a.parse(flags, args); done || err != nil {
		return err
	}
	src, err := a.Connect()
	if err != nil {
		return err
	}
	idx, err := a.Open(ctx, true)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, idx.Close()) }()
	res, err := library.Refresh(ctx, src, idx, *full, a.Now())
	if err != nil {
		return err
	}
	cov, err := idx.Coverage(ctx)
	if err != nil {
		return err
	}
	images, err := idx.Images(ctx)
	if err != nil {
		return err
	}
	if *asJSON {
		return a.json(struct {
			Added     int          `json:"added"`
			Updated   int          `json:"updated"`
			Removed   int          `json:"removed"`
			Unchanged int          `json:"unchanged"`
			Coverage  coverageJSON `json:"coverage"`
		}{res.Added, res.Updated, res.Removed, res.Unchanged, toJSON(cov)})
	}
	return a.print(fmt.Sprintf("%d added, %d updated, %d removed, %d unchanged posts and pages\n%s%s",
		res.Added, res.Updated, res.Removed, res.Unchanged, describeOriginals(images), describe(cov)))
}

func describeOriginals(images []library.Image) string {
	separate, unknown := 0, 0
	for _, i := range images {
		switch i.Original {
		case "":
			unknown++
		case i.URL:
		default:
			separate++
		}
	}
	s := fmt.Sprintf("Found a separate original file for %d of %d images.\n", separate, len(images))
	if unknown > 0 {
		s += fmt.Sprintf("%d images could not be checked for one. The next refresh tries again.\n", unknown)
	}
	return s
}

// ask opens an existing index and passes it to do.
func (a App) ask(ctx context.Context, do func(Index, library.Coverage) error) (err error) {
	idx, err := a.Open(ctx, false)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, idx.Close()) }()
	cov, err := idx.Coverage(ctx)
	if err != nil {
		return err
	}
	if cov.RefreshedAt.IsZero() {
		return ErrNoIndex // the first refresh failed after it created the file
	}
	return do(idx, cov)
}

func (a App) images(ctx context.Context, args []string) error {
	flags := flag.NewFlagSet("images", flag.ContinueOnError)
	unused := flags.Bool("unused", false, "")
	asJSON := flags.Bool("json", false, "")
	if _, done, err := a.parse(flags, args); done || err != nil {
		return err
	}
	return a.ask(ctx, func(idx Index, cov library.Coverage) error {
		if *unused && !cov.ProvesUnused() {
			return fmt.Errorf("cannot tell which images are unused. %s", strings.TrimSpace(describe(cov)))
		}
		all, err := idx.Images(ctx)
		if err != nil {
			return err
		}
		shown := []imageJSON{}
		for _, i := range all {
			if !*unused || i.Uses == 0 {
				shown = append(shown, toImageJSON(i))
			}
		}
		if *asJSON {
			return a.json(struct {
				Coverage coverageJSON `json:"coverage"`
				Images   []imageJSON  `json:"images"`
			}{toJSON(cov), shown})
		}
		if *unused && len(shown) == 0 {
			return a.print("No known image is unused.\n" + describe(cov))
		}
		var b strings.Builder
		for _, i := range shown {
			fmt.Fprintf(&b, "%5d  %s\n", i.Uses, clean(i.URL))
		}
		fmt.Fprintf(&b, "\n%d images. %s", len(shown), describe(cov))
		if *unused {
			b.WriteString("No post, page, tag, author, newsletter or site setting uses these. Before you delete one, check your theme\nand its settings, code injection, snippets and the emails members get: altsheet does not read those.\n")
		}
		return a.print(b.String())
	})
}

func (a App) whereUsed(ctx context.Context, args []string) error {
	flags := flag.NewFlagSet("where-used", flag.ContinueOnError)
	asJSON := flags.Bool("json", false, "")
	got, done, err := a.parse(flags, args, "an image")
	if done || err != nil {
		return err
	}
	return a.ask(ctx, func(idx Index, cov library.Coverage) error {
		all, err := idx.Images(ctx)
		if err != nil {
			return err
		}
		found, err := a.find(all, got[0], cov)
		if err != nil {
			return err
		}

		uses := []useJSON{}
		var b strings.Builder
		for _, i := range found {
			places, err := idx.WhereUsed(ctx, i.URL)
			if err != nil {
				return err
			}
			writeUses(&b, i, places)
			uses = append(uses, toUsesJSON(places)...)
		}
		if *asJSON {
			return a.json(struct {
				Coverage coverageJSON `json:"coverage"`
				Uses     []useJSON    `json:"uses"`
			}{toJSON(cov), uses})
		}
		return a.print(b.String() + describe(cov))
	})
}

// find returns every image that wanted can mean, and an error if there is none.
func (a App) find(all []library.Image, wanted string, cov library.Coverage) ([]library.Image, error) {
	found := library.Find(all, a.Upload(wanted))
	if len(found) == 0 {
		return nil, fmt.Errorf("no image %q in the index. %s", wanted, strings.TrimSpace(describe(cov)))
	}
	return found, nil
}

func (a App) decorative(ctx context.Context, args []string) error {
	flags := flag.NewFlagSet("decorative", flag.ContinueOnError)
	undo := flags.Bool("undo", false, "")
	asJSON := flags.Bool("json", false, "")
	got, done, err := a.parseAny(flags, args)
	if done || err != nil {
		return err
	}
	if *undo && len(got) == 0 {
		return mistake{errors.New("decorative --undo needs an image")}
	}
	return a.ask(ctx, func(idx Index, cov library.Coverage) error {
		all, err := idx.Images(ctx)
		if err != nil {
			return err
		}
		// Find every image before marking any, so that a wrong name changes nothing.
		var chosen []library.Image
		for _, wanted := range got {
			found, err := a.find(all, wanted, cov)
			if err != nil {
				return err
			}
			if len(found) > 1 {
				var addresses []string
				for _, i := range found {
					addresses = append(addresses, i.URL)
				}
				return fmt.Errorf("%q fits %d images, so give the address: %s", wanted, len(found), strings.Join(addresses, ", "))
			}
			chosen = append(chosen, found[0])
		}
		var b strings.Builder
		for _, i := range chosen {
			if err := idx.SetDecorative(ctx, i.URL, !*undo); err != nil {
				return err
			}
			state := "is marked as decorative"
			if *undo {
				state = "is no longer marked as decorative"
			}
			fmt.Fprintf(&b, "%s %s\n", clean(i.URL), state)
		}
		if len(chosen) > 0 && !*asJSON {
			return a.print(b.String())
		}
		if all, err = idx.Images(ctx); err != nil {
			return err
		}
		marked := []imageJSON{}
		for _, i := range all {
			if i.Decorative {
				marked = append(marked, toImageJSON(i))
				fmt.Fprintf(&b, "%5d  %s\n", i.Uses, clean(i.URL))
			}
		}
		if *asJSON {
			return a.json(struct {
				Images []imageJSON `json:"images"`
			}{marked})
		}
		if len(marked) == 0 {
			return a.print("No image is marked as decorative.\n")
		}
		return a.print(b.String())
	})
}

// writeUses prints an image and every place that uses it.
func writeUses(b *strings.Builder, i library.Image, places []library.Placement) {
	fmt.Fprintf(b, "%s\n", clean(i.URL))
	if i.Original != "" && i.Original != i.URL {
		fmt.Fprintf(b, "original: %s\n", clean(i.Original))
	}
	if i.Decorative {
		b.WriteString("marked as decorative\n")
	}
	w := tabwriter.NewWriter(b, 0, 0, 2, ' ', 0)
	for _, p := range places {
		_, _ = fmt.Fprintf(w, "  %s\t%s\t%s\n", title(p.Document), roleName(p.Use.Role), altText(p.Use))
	}
	_ = w.Flush() // writing to a strings.Builder does not fail
	if len(places) == 0 {
		b.WriteString("  nothing that Altsheet reads uses it\n")
	}
	b.WriteString("\n")
}

func (a App) search(ctx context.Context, args []string) error {
	flags := flag.NewFlagSet("search", flag.ContinueOnError)
	asJSON := flags.Bool("json", false, "")
	got, done, err := a.parseAny(flags, args)
	if done || err != nil {
		return err
	}
	words := strings.Join(got, " ")
	if !strings.ContainsFunc(words, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsNumber(r) }) {
		return mistake{errors.New("search needs a word to look for")}
	}
	return a.ask(ctx, func(idx Index, cov library.Coverage) error {
		found, err := idx.Search(ctx, words)
		if err != nil {
			return err
		}
		images := []foundJSON{}
		var b strings.Builder
		for _, i := range found {
			places, err := idx.WhereUsed(ctx, i.URL)
			if err != nil {
				return err
			}
			writeUses(&b, i, places)
			images = append(images, foundJSON{i.URL, toImageJSON(i).Original, toUsesJSON(places)})
		}
		if *asJSON {
			return a.json(struct {
				Coverage coverageJSON `json:"coverage"`
				Images   []foundJSON  `json:"images"`
			}{toJSON(cov), images})
		}
		fmt.Fprintf(&b, "%s found. %s", countImages(len(found)), describe(cov))
		return a.print(b.String())
	})
}

const audits = "alt-text, social-cards, broken-images, external-images or duplicates"

func (a App) audit(ctx context.Context, args []string) error {
	flags := flag.NewFlagSet("audit", flag.ContinueOnError)
	asJSON := flags.Bool("json", false, "")
	got, done, err := a.parse(flags, args, "something to check: "+audits)
	if done || err != nil {
		return err
	}
	check := a.auditAltText
	switch got[0] {
	case "alt-text":
	case "social-cards":
		check = a.auditSocialCards
	case "broken-images":
		check = a.auditBroken
	case "external-images":
		check = a.auditExternal
	case "duplicates":
		check = a.auditDuplicates
	default:
		return mistake{fmt.Errorf("cannot audit %q; try %s", got[0], audits)}
	}
	return a.ask(ctx, func(idx Index, cov library.Coverage) error { return check(ctx, idx, cov, *asJSON) })
}

func (a App) auditAltText(ctx context.Context, idx Index, cov library.Coverage, asJSON bool) error {
	report, err := audit.AltTextIn(ctx, idx)
	if err != nil {
		return err
	}
	if asJSON {
		findings := []findingJSON{}
		for _, f := range report.Findings {
			findings = append(findings, findingJSON{string(f.Problem), toUseJSON(f.Placement)})
		}
		return a.json(struct {
			Coverage   coverageJSON  `json:"coverage"`
			Checked    int           `json:"checked"`
			Decorative int           `json:"decorative"`
			Findings   []findingJSON `json:"findings"`
		}{toJSON(cov), report.Checked, report.Decorative, findings})
	}
	decorative := ""
	if report.Decorative > 0 {
		decorative = places(report.Decorative) + " left out, because the image is marked as decorative.\n"
	}
	if len(report.Findings) == 0 {
		return a.print(fmt.Sprintf("No problems found in %s.\n%s%s", places(report.Checked), decorative, describe(cov)))
	}
	var b strings.Builder
	w := tabwriter.NewWriter(&b, 0, 0, 2, ' ', 0)
	var last library.Ref
	for i, f := range report.Findings {
		d, u := f.Placement.Document, f.Placement.Use
		if i == 0 || d.Ref() != last {
			_ = w.Flush() // writing to a strings.Builder does not fail
			if i > 0 {
				b.WriteString("\n")
			}
			fmt.Fprintf(&b, "%s\n%s\n", title(d), clean(d.URL))
			last = d.Ref()
		}
		_, _ = fmt.Fprintf(w, "  %s\t%s\t%s\n", problemText(f), roleName(u.Role), clean(path.Base(u.URL)))
	}
	_ = w.Flush()
	fmt.Fprintf(&b, "\n%d of %s need attention. %s%s", len(report.Findings), places(report.Checked), decorative, describe(cov))
	return a.print(b.String())
}

func (a App) auditSocialCards(ctx context.Context, idx Index, cov library.Coverage, asJSON bool) error {
	docs, err := idx.Documents(ctx)
	if err != nil {
		return err
	}
	report := audit.SocialCards(docs)
	if asJSON {
		findings := []cardFindingJSON{}
		for _, f := range report.Findings {
			findings = append(findings, cardFindingJSON{string(f.Problem), f.Facebook, f.X, toDocumentJSON(f.Document)})
		}
		return a.json(struct {
			Coverage     coverageJSON      `json:"coverage"`
			Checked      int               `json:"checked"`
			FeatureImage int               `json:"feature_image_for_both"`
			Findings     []cardFindingJSON `json:"findings"`
		}{toJSON(cov), report.Checked, report.FeatureImage, findings})
	}
	var b strings.Builder
	for _, f := range report.Findings {
		fmt.Fprintf(&b, "%s\n%s\n", title(f.Document), clean(f.Document.URL))
		if f.Problem == audit.CardsDiffer {
			b.WriteString("  the two cards show different images, and only one of them was set\n")
		}
		fmt.Fprintf(&b, "  Facebook card: %s\n  X card:        %s\n\n", cardImage(f.Facebook), cardImage(f.X))
	}
	fmt.Fprintf(&b, "%d of %d posts and pages need attention. %d use their feature image for both cards, which works.\n%s",
		len(report.Findings), report.Checked, report.FeatureImage, describe(cov))
	return a.print(b.String())
}

func (a App) auditBroken(ctx context.Context, idx Index, cov library.Coverage, asJSON bool) error {
	uses, err := idx.AllUses(ctx)
	if err != nil {
		return err
	}
	report, err := audit.Broken(ctx, a.Checker, uses)
	if err != nil {
		return fmt.Errorf("check the images: %w", err)
	}
	if asJSON {
		return a.json(struct {
			Coverage coverageJSON       `json:"coverage"`
			Checked  int                `json:"checked"`
			Broken   []imageFindingJSON `json:"broken"`
			Unknown  []imageFindingJSON `json:"unknown"`
		}{toJSON(cov), report.Checked, toImageFindingsJSON(report.Broken), toImageFindingsJSON(report.Unknown)})
	}
	var b strings.Builder
	if len(report.Broken) > 0 {
		b.WriteString("Broken:\n\n")
		writeImages(&b, report.Broken)
	}
	if len(report.Unknown) > 0 {
		b.WriteString("Could not be checked, so these may be fine:\n\n")
		writeImages(&b, report.Unknown)
	}
	fmt.Fprintf(&b, "Broken: %d of %d images. Could not be checked: %d.\n%s",
		len(report.Broken), report.Checked, len(report.Unknown), describe(cov))
	return a.print(b.String())
}

func (a App) auditExternal(ctx context.Context, idx Index, cov library.Coverage, asJSON bool) error {
	uses, err := idx.AllUses(ctx)
	if err != nil {
		return err
	}
	report := audit.External(uses, a.Storage)
	if asJSON {
		return a.json(struct {
			Coverage coverageJSON       `json:"coverage"`
			Checked  int                `json:"checked"`
			External []imageFindingJSON `json:"external"`
		}{toJSON(cov), report.Checked, toImageFindingsJSON(report.Images)})
	}
	var b strings.Builder
	writeImages(&b, report.Images)
	fmt.Fprintf(&b, "On another server: %d of %d images.\n%s", len(report.Images), report.Checked, describe(cov))
	return a.print(b.String())
}

func (a App) auditDuplicates(ctx context.Context, idx Index, cov library.Coverage, asJSON bool) error {
	images, err := idx.Images(ctx)
	if err != nil {
		return err
	}
	uses, err := idx.AllUses(ctx)
	if err != nil {
		return err
	}
	report, err := audit.Duplicates(ctx, a.Files, images, uses)
	if err != nil {
		return fmt.Errorf("compare the images: %w", err)
	}
	if asJSON {
		return a.json(struct {
			Coverage coverageJSON       `json:"coverage"`
			Checked  int                `json:"checked"`
			SameFile [][]imageJSON      `json:"same_file"`
			SameName [][]imageJSON      `json:"same_name"`
			Unknown  []imageFindingJSON `json:"unknown"`
		}{toJSON(cov), report.Checked, toGroupsJSON(report.SameFile), toGroupsJSON(report.SameName), toImageFindingsJSON(report.Unknown)})
	}
	var b strings.Builder
	if len(report.SameFile) > 0 {
		b.WriteString("Same file, uploaded more than once:\n\n")
		writeGroups(&b, report.SameFile)
	}
	if len(report.SameName) > 0 {
		b.WriteString("Same name, but not the same file as far as is known. Compare them yourself:\n\n")
		writeGroups(&b, report.SameName)
	}
	if len(report.Unknown) > 0 {
		b.WriteString("Could not be read, so only the names were compared:\n\n")
		writeImages(&b, report.Unknown)
	}
	fmt.Fprintf(&b, "Compared %s. Groups of the same file: %d. Groups of the same name only: %d.\n%s",
		countImages(report.Checked), len(report.SameFile), len(report.SameName), describe(cov))
	return a.print(b.String())
}

// writeGroups prints each image with the number of times it is used.
func writeGroups(b *strings.Builder, groups [][]library.Image) {
	for _, g := range groups {
		for _, i := range g {
			fmt.Fprintf(b, "%5d  %s\n", i.Uses, clean(i.URL))
		}
		b.WriteString("\n")
	}
}

func countImages(n int) string {
	if n == 1 {
		return "1 image"
	}
	return fmt.Sprintf("%d images", n)
}

// writeImages prints each image with the reason it is listed and the places that use it.
func writeImages(b *strings.Builder, images []audit.ImageFinding) {
	for _, i := range images {
		fmt.Fprintf(b, "%s\n  %s\n", clean(i.URL), clean(i.Detail))
		w := tabwriter.NewWriter(b, 0, 0, 2, ' ', 0)
		for _, p := range i.Uses {
			_, _ = fmt.Fprintf(w, "  %s\t%s\n", title(p.Document), roleName(p.Use.Role))
		}
		_ = w.Flush() // writing to a strings.Builder does not fail
		b.WriteString("\n")
	}
}

func cardImage(imageURL string) string {
	if imageURL == "" {
		return "no image of its own; Ghost shows the site-wide one, if there is one"
	}
	return clean(path.Base(imageURL))
}

func places(n int) string {
	if n == 1 {
		return "1 place"
	}
	return fmt.Sprintf("%d places", n)
}

func problemText(f audit.Finding) string {
	alt := clean(f.Placement.Use.Alt)
	switch f.Problem {
	case audit.Missing:
		return "no alt text"
	case audit.FileName:
		return fmt.Sprintf("a file name: %q", alt)
	case audit.SameAsCaption:
		return "repeats the caption"
	case audit.Placeholder:
		return fmt.Sprintf("says nothing: %q", alt)
	}
	return string(f.Problem)
}

func title(d library.Document) string {
	if !d.Kind.IsArticle() {
		return clean(d.Title) + " (" + string(d.Kind) + ")"
	}
	if d.Status == "published" {
		return clean(d.Title)
	}
	return clean(d.Title) + " (" + clean(d.Status) + ")"
}

func roleName(r library.Role) string {
	switch r {
	case library.RoleFeature:
		return "feature image"
	case library.RoleOpenGraph:
		return "Facebook card"
	case library.RoleTwitter:
		return "X card"
	case library.RoleContent:
		return "in the text"
	case library.RoleCard:
		return "card image"
	case library.RoleLinkPreview:
		return "link preview"
	case library.RoleTag:
		return "tag image"
	case library.RoleProfile:
		return "author photo"
	case library.RoleCover:
		return "cover image"
	case library.RoleHeader:
		return "newsletter header"
	case library.RoleLogo:
		return "site logo"
	case library.RoleIcon:
		return "site icon"
	}
	return string(r)
}

// altText describes the alt text only where an author can set it.
func altText(u library.ImageUse) string {
	if !u.Role.HasAltText() {
		return ""
	}
	if u.Alt == "" {
		return "no alt text"
	}
	return "alt: " + clean(u.Alt)
}

// describe says what the numbers are based on.
func describe(c library.Coverage) string {
	s := fmt.Sprintf("From %d posts and pages, read %s.\n", c.Documents, c.RefreshedAt.Local().Format("2006-01-02 15:04"))
	if !c.BeyondPosts {
		s += "Images of tags, authors, newsletters and the site itself are not read yet. Run refresh to read them.\n"
	}
	if c.NotRead != "" {
		s += fmt.Sprintf("Not read, because the role of the key does not allow it: %s.\n", c.NotRead)
	}
	if c.Unread > 0 {
		s += fmt.Sprintf("%d could not be read completely, so some uses may be missing.\n", c.Unread)
	}
	if !c.SeesEverything {
		s += "Read with a Content API key, which does not show drafts or hidden content. An Admin API key does.\n"
	}
	return s
}

// clean replaces control characters, so that text from a site cannot drive the terminal.
func clean(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) {
			return ' '
		}
		return r
	}, s)
}

func (a App) json(v any) error {
	enc := json.NewEncoder(a.Stdout)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

// The JSON types are separate from the library's own, so that a change inside the program
// does not change what scripts receive.

type coverageJSON struct {
	RefreshedAt    time.Time `json:"refreshed_at"`
	SeesEverything bool      `json:"sees_everything"`
	BeyondPosts    bool      `json:"beyond_posts"`
	Documents      int       `json:"documents"`
	Unread         int       `json:"unread"`
	NotRead        string    `json:"not_read"`
}

func toJSON(c library.Coverage) coverageJSON {
	return coverageJSON{c.RefreshedAt, c.SeesEverything, c.BeyondPosts, c.Documents, c.Unread, c.NotRead}
}

type imageJSON struct {
	URL string `json:"url"`
	// Original is null if it is not known, and equal to url if there is no other file.
	Original   *string `json:"original"`
	Uses       int     `json:"uses"`
	Decorative bool    `json:"decorative"`
}

func toImageJSON(i library.Image) imageJSON {
	j := imageJSON{URL: i.URL, Uses: i.Uses, Decorative: i.Decorative}
	if i.Original != "" {
		j.Original = &i.Original
	}
	return j
}

func toGroupsJSON(groups [][]library.Image) [][]imageJSON {
	out := [][]imageJSON{}
	for _, g := range groups {
		var images []imageJSON
		for _, i := range g {
			images = append(images, toImageJSON(i))
		}
		out = append(out, images)
	}
	return out
}

// foundJSON is an image with its uses. Original is as in imageJSON.
type foundJSON struct {
	Image    string    `json:"image"`
	Original *string   `json:"original"`
	Uses     []useJSON `json:"uses"`
}

type documentJSON struct {
	ID        string    `json:"id"`
	Kind      string    `json:"kind"`
	Title     string    `json:"title"`
	URL       string    `json:"url"`
	Status    string    `json:"status"`
	UpdatedAt time.Time `json:"updated_at"`
}

type useJSON struct {
	Image    string       `json:"image"`
	Role     string       `json:"role"`
	Alt      string       `json:"alt"`
	Caption  string       `json:"caption"`
	Document documentJSON `json:"document"`
}

func toUseJSON(p library.Placement) useJSON {
	d, u := p.Document, p.Use
	return useJSON{
		Image: u.URL, Role: string(u.Role), Alt: u.Alt, Caption: u.Caption,
		Document: toDocumentJSON(d),
	}
}

func toUsesJSON(places []library.Placement) []useJSON {
	out := []useJSON{}
	for _, p := range places {
		out = append(out, toUseJSON(p))
	}
	return out
}

func toDocumentJSON(d library.Document) documentJSON {
	return documentJSON{d.ID, string(d.Kind), d.Title, d.URL, d.Status, d.UpdatedAt}
}

type cardFindingJSON struct {
	Problem  string       `json:"problem"`
	Facebook string       `json:"facebook"`
	X        string       `json:"x"`
	Document documentJSON `json:"document"`
}

type imageFindingJSON struct {
	Image  string    `json:"image"`
	Detail string    `json:"detail"`
	Uses   []useJSON `json:"uses"`
}

func toImageFindingsJSON(images []audit.ImageFinding) []imageFindingJSON {
	out := []imageFindingJSON{}
	for _, i := range images {
		out = append(out, imageFindingJSON{i.URL, i.Detail, toUsesJSON(i.Uses)})
	}
	return out
}

type findingJSON struct {
	Problem string `json:"problem"`
	useJSON
}
