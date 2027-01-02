package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yuin/goldmark"
)

// These tests run plan, apply, undo and history against a stand-in for Ghost that stores what is
// written to it.

const edited = "2026-10-12T08:30:00.000Z"

// singleID returns the id in the address of one post or page, or "" for a list.
func singleID(path string) string {
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) == 5 {
		return parts[4]
	}
	return ""
}

func field(doc, name string) string {
	var m map[string]any
	_ = json.Unmarshal([]byte(doc), &m)
	s, _ := m[name].(string)
	return s
}

// filtered answers filter=id:[a,b] as Ghost does.
func filtered(items []string, filter string) []string {
	ids, ok := strings.CutPrefix(filter, "id:[")
	if !ok {
		return items
	}
	wanted := strings.Split(strings.TrimSuffix(ids, "]"), ",")
	var out []string
	for _, i := range items {
		if slices.Contains(wanted, field(i, "id")) {
			out = append(out, i)
		}
	}
	return out
}

func refuse(w http.ResponseWriter, code int) {
	w.WriteHeader(code)
	_, _ = io.WriteString(w, `{"errors":[{"message":"the stand-in refused"}]}`)
}

// serveOne reads or changes one post or page.
func (b *blog) serveOne(w http.ResponseWriter, r *http.Request, resource string, items []string, id string) {
	n := slices.IndexFunc(items, func(i string) bool { return field(i, "id") == id })
	if n < 0 || (b.lost && b.failed && id == b.failPut) {
		code := http.StatusNotFound
		if n >= 0 {
			code = http.StatusInternalServerError
		}
		refuse(w, code)
		return
	}
	if r.Method == http.MethodPut {
		if b.onPut != nil {
			b.onPut(id)
		}
		if id == b.failPut {
			b.failed = true
			code := http.StatusUnprocessableEntity
			if b.lost || b.broken {
				code = http.StatusInternalServerError
			}
			refuse(w, code)
			return
		}
		var body map[string][]map[string]any
		var doc map[string]any
		if json.NewDecoder(r.Body).Decode(&body) != nil || len(body[resource]) != 1 || json.Unmarshal([]byte(items[n]), &doc) != nil {
			refuse(w, http.StatusUnprocessableEntity)
			return
		}
		sent := body[resource][0]
		if b.race { // saved by someone else since it was read
			doc["updated_at"] = "2026-10-12T23:00:00.000Z"
		}
		// Ghost refuses a late change to the text, but not one to the feature image's alt text.
		if _, ok := sent["lexical"]; ok && sent["updated_at"] != doc["updated_at"] {
			refuse(w, http.StatusConflict)
			return
		}
		for _, name := range []string{"lexical", "feature_image_alt"} {
			if v, ok := sent[name]; ok {
				doc[name] = v
			}
		}
		b.saved++
		if b.quick {
			b.saved = 0
		}
		doc["updated_at"] = time.Date(2026, 10, 13, 0, b.saved, 0, 0, time.UTC).Format("2006-01-02T15:04:05.000Z")
		items[n] = stored(doc)
	}
	_, _ = fmt.Fprintf(w, `{%q:[%s]}`, resource, items[n])
}

// stored derives the html from the lexical and returns the document.
func stored(doc map[string]any) string {
	if lexical, ok := doc["lexical"].(string); ok {
		var tree struct {
			Root struct{ Children []map[string]any }
		}
		_ = json.Unmarshal([]byte(lexical), &tree)
		var html strings.Builder
		img := func(n map[string]any) {
			src, _ := n["src"].(string)
			alt, _ := n["alt"].(string)
			fmt.Fprintf(&html, `<img src="%s" alt="%s">`, src, strings.ReplaceAll(alt, `"`, "&quot;"))
		}
		for _, n := range tree.Root.Children {
			switch n["type"] {
			case "image":
				img(n)
			case "html":
				s, _ := n["html"].(string)
				html.WriteString(s)
			case "markdown":
				s, _ := n["markdown"].(string)
				if err := goldmark.Convert([]byte(s), &html); err != nil {
					panic(err)
				}
			}
		}
		doc["html"] = html.String()
	}
	var out bytes.Buffer
	enc := json.NewEncoder(&out)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(doc)
	return strings.TrimSpace(out.String())
}

func id(n int) string { return fmt.Sprintf("%024d", n) }

func (b *blog) image(name string) string { return b.URL + "/content/images/2026/10/" + name }

// article is a published post or page with the nodes in its text.
func (b *blog) article(n int, status string, nodes ...map[string]any) map[string]any {
	lexical, _ := json.Marshal(map[string]any{"root": map[string]any{"children": nodes}})
	return map[string]any{"id": id(n), "title": fmt.Sprintf("Post %d", n), "url": fmt.Sprintf("%s/%d/", b.URL, n),
		"status": status, "updated_at": edited, "lexical": string(lexical)}
}

// pictureNode is an image card. The name can be followed by "=" and an alt text.
func (b *blog) pictureNode(image string) map[string]any {
	name, alt, _ := strings.Cut(image, "=")
	return map[string]any{"type": "image", "src": b.image(name), "alt": alt}
}

func (b *blog) post(n int, images ...string) string {
	var nodes []map[string]any
	for _, i := range images {
		nodes = append(nodes, b.pictureNode(i))
	}
	return stored(b.article(n, "published", nodes...))
}

func (b *blog) htmlCard(image string) map[string]any {
	return map[string]any{"type": "html", "html": `<img src="` + b.image(image) + `">`}
}

// newSite is a blog that may be written to, with the posts that posts returns.
func newSite(t *testing.T, posts func(*blog) []string) (*blog, *ollama) {
	t.Helper()
	b, o := newSuggest(t, "unused.png")
	b.writable = true
	b.write = "1"
	b.posts = posts(b)
	b.ok(t, "refresh", "--full")
	return b, o
}

// accept has the model suggest a text for every place, and accepts them all.
func (b *blog) accept(t *testing.T) {
	t.Helper()
	b.suggest(t, "--model", "ollama/seer", "--drafts")
	args := []string{"suggestions", "accept"}
	for _, s := range b.list(t).Suggestions {
		args = append(args, fmt.Sprint(s.ID))
	}
	b.ok(t, args...)
}

const text = "Boats tied up in a small harbour"

// wrote runs a command that writes and must succeed. It says its progress on stderr.
func (b *blog) wrote(t *testing.T, args ...string) (stdout, stderr string) {
	t.Helper()
	code, out, errs := b.run(t, args...)
	if code != 0 {
		t.Fatalf("%v: exit %d, stdout %q, stderr %q", args, code, out, errs)
	}
	return out, errs
}

type changed struct {
	Posts []struct {
		Document struct{ ID, Title, Status string }
		Edits    []struct {
			Image, Role, Old, New string
			Places                int
			InCards               int `json:"in_cards"`
		}
	}
	LeftOut []struct {
		Document    struct{ ID string }
		Image, Role string
		Alt, Reason string
		InCard      bool `json:"in_card"`
	} `json:"left_out"`
	Written, Unknown []struct {
		Record int64
		Edits  []struct{ Old, New string }
	}
	NotReached []struct{ Document struct{ ID string } } `json:"not_reached"`
}

func TestPlanChangesNothing(t *testing.T) {
	b, _ := newSite(t, func(b *blog) []string { return []string{b.post(1, "a.png", "b.png=A boat at the quay")} })
	contains(t, b.ok(t, "plan"), "No accepted suggestion is waiting")
	b.accept(t)
	before := b.posts[0]
	b.write = "" // plan needs no setting
	out := b.ok(t, "plan")
	contains(t, out, "Post 1\n  in the text, a.png\n    new: "+text, "1 alt text in 1 post to change", "Nothing was changed")
	if strings.Contains(out, "b.png") || strings.Contains(out, "old:") || b.posts[0] != before || b.writes.Load() != 0 {
		t.Errorf("got:\n%s", out)
	}
	var got changed
	decode(t, b.ok(t, "plan", "--json"), &got)
	if len(got.Posts) != 1 || len(got.Posts[0].Edits) != 1 || got.Posts[0].Edits[0].New != text || got.LeftOut == nil {
		t.Errorf("got %+v", got)
	}
}

// Ghost keeps whole seconds, so the time cannot show that a post was written twice in one.
func TestTwoWritesInOneSecond(t *testing.T) {
	b, _ := newSite(t, func(b *blog) []string {
		return []string{stored(b.article(1, "published", b.pictureNode("a.png")))}
	})
	b.accept(t)
	b.quick = true
	b.wrote(t, "apply", "--yes")
	b.wrote(t, "undo", "1", "--yes")
	contains(t, b.ok(t, "suggestions"), "1 open")
}

func TestApplyThenUndo(t *testing.T) {
	b, _ := newSite(t, func(b *blog) []string {
		doc := b.article(1, "published", b.pictureNode("a.png"), b.pictureNode("a.png"))
		doc["feature_image"] = b.image("f.png")
		return []string{stored(doc)}
	})
	b.pages = []string{b.post(2, "p.png")}
	b.ok(t, "refresh")
	b.accept(t)
	original := b.posts[0]

	b.stdin = "y\n"
	out, errs := b.wrote(t, "apply")
	t.Logf("apply printed:\n%s%s", errs, out)
	contains(t, errs, "Change 4 alt texts in 2 posts on "+b.URL+"? [y/N]", "1 of 2: Post 1", "2 of 2: Post 2")
	contains(t, out, "feature image, f.png", "Written:", "write 1: Post 1, 3 alt texts", "write 2: Post 2, 1 alt text", "altsheet undo <n>")
	contains(t, b.posts[0], `"feature_image_alt":"`+text+`"`, `\"alt\":\"`+text+`\"`)
	contains(t, b.ok(t, "audit", "alt-text"), "No problems found")
	contains(t, b.ok(t, "suggestions"), "0 open, 0 accepted")

	out, errs = b.wrote(t, "undo", "1", "--yes")
	contains(t, out, "old: "+text, "new: no alt text", "write 3: Post 1, 3 alt texts")
	if strings.Contains(errs, "[y/N]") || strings.Contains(b.posts[0], text) {
		t.Errorf("stderr %q, post %s", errs, b.posts[0])
	}
	contains(t, b.ok(t, "suggestions"), "2 open")
	contains(t, b.ok(t, "audit", "alt-text"), "a.png", "f.png")

	code, out, errs := b.run(t, "undo", "1", "--yes")
	if code != 1 || out != "" || !strings.Contains(errs, "already taken back by write 3") {
		t.Errorf("undo twice: exit %d, %q, %q", code, out, errs)
	}

	// Taking back the undo brings the texts back, and leaves the suggestions as they are, also
	// ones that have been accepted again since.
	b.ok(t, "suggestions", "accept", "1", "2")
	b.wrote(t, "undo", "3", "--yes")
	contains(t, b.posts[0], text)
	contains(t, b.ok(t, "audit", "alt-text"), "No problems found")
	redone := b.posts[0]
	b.posts[0] = strings.Replace(original, edited, "2026-10-20T00:00:00.000Z", 1)
	b.ok(t, "refresh")
	contains(t, b.ok(t, "suggestions"), "0 open, 2 accepted")
	b.posts[0] = redone
	b.ok(t, "refresh")

	// Write 4 took back write 3, so write 1 is in force again.
	listed := b.ok(t, "history")
	contains(t, listed, "4  ", "done, undoes 3", "done, undoes 1, undone by 4", "3 alt texts", "Post 2")
	if strings.Contains(listed, "undone by 3") {
		t.Errorf("got:\n%s", listed)
	}
	var history struct {
		Writes []struct {
			Record, Undoes int64
			UndoneBy       int64 `json:"undone_by"`
			AltTexts       int   `json:"alt_texts"`
			State          string
			At             time.Time
			Document       struct{ Title string }
		}
	}
	decode(t, b.ok(t, "history", "--json"), &history)
	if w := history.Writes; len(w) != 4 || w[0].Record != 4 || w[3].UndoneBy != 0 || w[1].UndoneBy != 4 || w[1].Undoes != 1 || w[3].AltTexts != 3 || w[3].State != "done" || w[3].At.IsZero() {
		t.Errorf("got %+v", history)
	}
	// The copy is the post as the site sent it before the write, and nothing else.
	if got := b.ok(t, "history", "copy", "1"); got != original {
		t.Errorf("copy:\n%s\nwant:\n%s", got, original)
	}
}

func TestUndoResultReopensOnlyWhatWasPutBack(t *testing.T) {
	b, _ := newSite(t, func(b *blog) []string { return []string{b.post(1, "a.png", "b.png")} })
	b.accept(t)
	b.wrote(t, "apply", "--yes")
	// Someone changes one of the two in the editor.
	var doc map[string]any
	decode(t, b.posts[0], &doc)
	doc["lexical"] = strings.Replace(doc["lexical"].(string), text, "Edited by hand", 1)
	b.posts[0] = stored(doc)
	out, _ := b.wrote(t, "undo", "1", "--yes")
	contains(t, out, "no longer the one that was written", "write 2: Post 1, 1 alt text")
	contains(t, b.posts[0], "Edited by hand")
}

func TestLockClosed(t *testing.T) {
	b, _ := newSite(t, func(b *blog) []string { return []string{b.post(1, "a.png")} })
	b.accept(t)
	var requests int
	inner := b.Config.Handler
	b.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { requests++; inner.ServeHTTP(w, r) })
	for _, setting := range []string{"", "0", "true"} {
		b.write = setting
		for _, args := range [][]string{{"apply", "--yes"}, {"undo", "1", "--yes"}, {"apply", "--json", "--yes"}} {
			code, out, errs := b.run(t, args...)
			if code != 1 || out != "" || !strings.Contains(errs, "ALTSHEET_WRITE=1") {
				t.Errorf("%q %v: exit %d, %q, %q", setting, args, code, out, errs)
			}
		}
	}
	if requests != 0 {
		t.Errorf("the site got %d requests", requests)
	}
}

func TestApplyAsks(t *testing.T) {
	b, _ := newSite(t, func(b *blog) []string { return []string{b.post(1, "a.png")} })
	b.accept(t)
	for _, typed := range []string{"n\n", "\n", "", "Yes please\n"} {
		b.stdin = typed
		code, out, errs := b.run(t, "apply")
		if code != 1 || !strings.Contains(errs, "nothing was changed") || strings.Contains(out, "Written") || b.writes.Load() != 0 {
			t.Errorf("%q: exit %d, %q, %q", typed, code, out, errs)
		}
	}
	b.stdin = "Y\n"
	b.wrote(t, "apply")
	contains(t, b.posts[0], text)
	// Nothing left to do: no question, and success.
	out, errs := b.wrote(t, "apply")
	contains(t, out, "Nothing to change")
	if errs != "" {
		t.Errorf("stderr %q", errs)
	}
}

// interrupt cancels when the question is asked, as Ctrl-C does.
type interrupt struct {
	bytes.Buffer
	cancel func()
}

func (i *interrupt) Write(p []byte) (int, error) {
	if bytes.Contains(p, []byte("[y/N]")) {
		i.cancel()
	}
	return i.Buffer.Write(p)
}

func TestInterruptAtTheQuestion(t *testing.T) {
	b, _ := newSite(t, func(b *blog) []string { return []string{b.post(1, "a.png")} })
	b.accept(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	stdin, typing := io.Pipe() // nothing is ever typed
	t.Cleanup(func() { _ = typing.Close() })
	errs := &interrupt{cancel: cancel}
	var out bytes.Buffer
	code := run(ctx, []string{"apply"}, b.env, stdin, &out, errs)
	if code != 1 || !strings.Contains(errs.String(), "nothing was changed") || b.writes.Load() != 0 {
		t.Errorf("exit %d, %q", code, errs.String())
	}
}

func TestPostEditedAfterTheRefresh(t *testing.T) {
	b, _ := newSite(t, func(b *blog) []string { return []string{b.post(1, "a.png")} })
	b.accept(t)
	b.posts[0] = strings.Replace(b.posts[0], edited, "2026-10-12T09:00:00.000Z", 1)
	contains(t, b.ok(t, "plan"), "Left out:", "Post 1: in the text, a.png: the post has changed since the last refresh; run refresh first", "Nothing to change")
	out, errs := b.wrote(t, "apply")
	contains(t, out, "run refresh first")
	if errs != "" || b.writes.Load() != 0 {
		t.Errorf("stderr %q", errs)
	}
}

func TestImageInAnHTMLCard(t *testing.T) {
	b, _ := newSite(t, func(b *blog) []string {
		return []string{stored(b.article(1, "published", b.htmlCard("card.png"), b.pictureNode("a.png")))}
	})
	b.accept(t)
	out := b.ok(t, "plan")
	t.Logf("plan printed:\n%s", out)
	contains(t, out, "WARNING: 1 image in an HTML or Markdown card is left alone.",
		"changing text inside your post", "--cards allows it, and changes only the alt text.", "  Post 1: in the text, card.png")
	if strings.Contains(out, "Left out:") {
		t.Errorf("the card is listed twice:\n%s", out)
	}
	raw := b.ok(t, "plan", "--json")
	var got changed
	decode(t, raw, &got)
	if len(got.LeftOut) != 1 || !got.LeftOut[0].InCard || !strings.HasSuffix(got.LeftOut[0].Image, "/card.png") {
		t.Errorf("got %s", raw)
	}
	out, errs := b.wrote(t, "apply", "--yes")
	contains(t, out, "WARNING", "card.png", "write 1: Post 1, 1 alt text")
	contains(t, errs, "1 of 1")
	contains(t, b.posts[0], `<img src=\"`+b.image("card.png")+`\">`)
	decode(t, b.ok(t, "apply", "--json", "--yes"), &got)
	if len(got.LeftOut) != 1 || !got.LeftOut[0].InCard || len(got.Written) != 0 {
		t.Errorf("got %+v", got)
	}
}

func TestCardsChangesACard(t *testing.T) {
	b, _ := newSite(t, func(b *blog) []string {
		return []string{stored(b.article(1, "published", b.htmlCard("card.png")))}
	})
	b.accept(t)
	contains(t, b.ok(t, "plan", "--cards"), "card.png", "new: "+text, "altsheet apply --cards")
	out, _ := b.wrote(t, "apply", "--cards", "--yes")
	contains(t, out, "write 1: Post 1, 1 alt text")
	contains(t, b.posts[0], text)
	b.wrote(t, "undo", "1", "--yes")
	if strings.Contains(b.posts[0], text) {
		t.Errorf("not taken back: %s", b.posts[0])
	}
}

func TestDraftsAndWeakTexts(t *testing.T) {
	b, _ := newSite(t, func(b *blog) []string {
		return []string{stored(b.article(1, "draft", b.pictureNode("a.png=image")))}
	})
	b.accept(t)
	contains(t, b.ok(t, "plan"), "Left out:", "Post 1 (draft): in the text, a.png: the image has a weak alt text already", "Nothing to change")
	contains(t, b.ok(t, "plan", "--replace"), "Post 1 (draft)\n  in the text, a.png\n    old: image\n    new: "+text, "altsheet apply --replace")
	out, _ := b.wrote(t, "apply", "--yes")
	contains(t, out, "Nothing to change")
	if b.writes.Load() != 0 {
		t.Error("written without --replace")
	}
	b.wrote(t, "apply", "--replace", "--yes")
	contains(t, b.posts[0], text)
}

func TestEditAtTheSameMoment(t *testing.T) {
	b, _ := newSite(t, func(b *blog) []string { return []string{b.post(1, "a.png")} })
	b.accept(t)
	b.race = true
	out, _ := b.wrote(t, "apply", "--yes")
	contains(t, out, "Nothing was written", "Post 1, 1 alt text: it was changed on the site at the same moment")
	if strings.Contains(b.posts[0], text) {
		t.Errorf("written: %s", b.posts[0])
	}
}

func threePosts(b *blog) []string {
	return []string{b.post(1, "a.png"), b.post(2, "b.png"), b.post(3, "c.png")}
}

func TestApplyStopsAtAnError(t *testing.T) {
	b, _ := newSite(t, threePosts)
	b.accept(t)
	b.failPut = id(2)
	code, out, errs := b.run(t, "apply", "--yes")
	if code != 1 {
		t.Errorf("exit %d", code)
	}
	contains(t, out, "write 1: Post 1", "Left out:", "Post 2, 1 alt text: the write failed", "Not reached:", "Post 3, 1 alt text")
	contains(t, errs, "422", "Post 2")
	contains(t, b.ok(t, "history"), "failed", "done")
	// The index has been refreshed after the one write.
	if out := b.ok(t, "audit", "alt-text"); strings.Contains(out, "a.png") {
		t.Errorf("not refreshed:\n%s", out)
	}
	code, _, errs = b.run(t, "undo", "2", "--yes")
	if code != 1 || !strings.Contains(errs, "failed, so there is nothing to take back") {
		t.Errorf("exit %d, %q", code, errs)
	}
}

func TestApplyWithAnUnknownOutcome(t *testing.T) {
	b, _ := newSite(t, threePosts)
	b.accept(t)
	b.failPut, b.lost = id(1), true
	code, out, errs := b.run(t, "apply", "--yes", "--json")
	var got changed
	decode(t, out, &got)
	if code != 1 || len(got.Unknown) != 1 || got.Unknown[0].Record != 1 || len(got.NotReached) != 2 || got.Written == nil || len(got.Written) != 0 {
		t.Errorf("exit %d, %s", code, out)
	}
	contains(t, errs, "outcome is not known")
	contains(t, b.ok(t, "history"), "outcome not known")
}

func TestRefreshFailsAfterAWrite(t *testing.T) {
	b, _ := newSite(t, func(b *blog) []string { return []string{b.post(1, "a.png")} })
	b.accept(t)
	b.noList = true
	code, out, errs := b.run(t, "apply", "--yes")
	if code != 1 {
		t.Errorf("exit %d", code)
	}
	contains(t, out, "write 1: Post 1")
	contains(t, errs, "the changes were made", "altsheet refresh")
}

func TestChangeMistakes(t *testing.T) {
	b, _ := newSite(t, func(b *blog) []string { return []string{b.post(1, "a.png")} })
	b.accept(t)
	contains(t, b.ok(t, "history"), "Nothing has been written")
	contains(t, b.ok(t, "history", "--json"), `"writes": []`)
	for _, tt := range []struct {
		args []string
		code int
		want string
	}{
		{[]string{"apply", "--json"}, 2, "--yes"},
		{[]string{"undo", "1", "--json"}, 2, "--yes"},
		{[]string{"apply", "extra"}, 2, "extra"},
		{[]string{"plan", "--yes"}, 2, "yes"},
		{[]string{"undo"}, 2, "number of a write"},
		{[]string{"undo", "one"}, 2, `"one" is not the number`},
		{[]string{"history", "nope"}, 2, "history copy"},
		{[]string{"history", "copy"}, 2, "history copy"},
		{[]string{"history", "copy", "x"}, 2, `"x" is not the number`},
		{[]string{"undo", "7", "--yes"}, 1, "there is no write 7"},
		{[]string{"history", "copy", "7"}, 1, "there is no write 7"},
	} {
		code, out, errs := b.run(t, tt.args...)
		if code != tt.code || out != "" || !strings.Contains(errs, tt.want) {
			t.Errorf("%v: exit %d, stdout %q, stderr %q", tt.args, code, out, errs)
		}
	}
	b.key = contentKey
	for _, args := range [][]string{{"plan"}, {"apply", "--yes"}, {"undo", "1", "--yes"}} {
		if code, out, errs := b.run(t, args...); code != 1 || out != "" || !strings.Contains(errs, "Admin API key") {
			t.Errorf("%v: exit %d, %q, %q", args, code, out, errs)
		}
	}
	if b.writes.Load() != 0 {
		t.Error("the site was written to")
	}
	contains(t, b.ok(t, "help"), "ALTSHEET_WRITE", "plan", "apply", "undo <n>", "history copy <n>")
}

func (b *blog) markdownCard(source string) map[string]any {
	return map[string]any{"type": "markdown", "markdown": source}
}

// A write without --cards is taken back without them: a card with the same image is not touched.
func TestUndoKeepsTheCardPermissionOfTheWrite(t *testing.T) {
	for _, held := range []string{"", text} {
		t.Run("card alt "+held, func(t *testing.T) {
			var card string
			b, _ := newSite(t, func(b *blog) []string {
				card = `<img src="` + b.image("a.png") + `" alt="` + held + `">`
				return []string{stored(b.article(1, "published", b.pictureNode("a.png"), map[string]any{"type": "html", "html": card}))}
			})
			b.accept(t)
			// The card as it stands in the post's Lexical.
			quoted, err := json.Marshal(card)
			if err != nil {
				t.Fatal(err)
			}
			b.wrote(t, "apply", "--yes")
			contains(t, field(b.posts[0], "lexical"), string(quoted))
			out, _ := b.wrote(t, "undo", "1", "--yes")
			contains(t, out, "write 2: Post 1, 1 alt text")
			contains(t, field(b.posts[0], "lexical"), string(quoted), `"alt":""`)
		})
	}
}

// With --cards, what still cannot be changed has one reason, in text and in JSON.
func TestCardsThatCannotBeChanged(t *testing.T) {
	const why = "cannot be told apart safely from the text around it"
	b, _ := newSite(t, func(b *blog) []string {
		return []string{stored(b.article(1, "published", b.markdownCard("![][r]\n\n[r]: "+b.image("card.png"))))}
	})
	b.accept(t)
	out := b.ok(t, "plan", "--cards")
	contains(t, out, "WARNING: 1 image in an HTML or Markdown card is left alone.", "Post 1: in the text, card.png", why)
	if strings.Contains(out, "--cards allows") {
		t.Errorf("got:\n%s", out)
	}
	var got changed
	decode(t, b.ok(t, "plan", "--cards", "--json"), &got)
	if len(got.LeftOut) != 1 || !got.LeftOut[0].InCard || !strings.Contains(got.LeftOut[0].Reason, why) {
		t.Errorf("got %+v", got)
	}
	decode(t, b.ok(t, "plan", "--json"), &got)
	if len(got.LeftOut) != 1 || strings.Contains(got.LeftOut[0].Reason, why) || strings.Contains(got.LeftOut[0].Reason, "--") {
		t.Errorf("without --cards: %+v", got)
	}
}

func TestMarkdownRefusesInThePlanAndTheRunGoesOn(t *testing.T) {
	b, _ := newSite(t, func(b *blog) []string {
		return []string{
			stored(b.article(1, "published", b.markdownCard("![]("+b.image("a.png")+")"))),
			b.post(2, "b.png"),
		}
	})
	b.accept(t)
	b.ok(t, "suggestions", "edit", "1", "A *starred* word")
	out, _ := b.wrote(t, "apply", "--cards", "--yes")
	contains(t, out, "would be read as formatting by Markdown", "write 1: Post 2, 1 alt text")
}

func TestPlanShowsEveryPlace(t *testing.T) {
	b, _ := newSite(t, func(b *blog) []string {
		return []string{
			b.post(1, "a.png", "a.png"),
			stored(b.article(2, "published", b.htmlCard("c.png"))),
			stored(b.article(3, "published", b.pictureNode("d.png"), b.htmlCard("d.png"))),
		}
	})
	b.accept(t)
	contains(t, b.ok(t, "plan", "--cards"), "a.png (2 places)\n", "c.png (in a card)\n", "d.png (2 places, 1 in a card)\n", "5 alt texts in 3 posts to change")
	var got changed
	decode(t, b.ok(t, "plan", "--cards", "--json"), &got)
	if e := got.Posts[2].Edits[0]; e.Places != 2 || e.InCards != 1 {
		t.Errorf("got %+v", got.Posts)
	}
	// Without --cards the third post has one place, and a warning for the other.
	contains(t, b.ok(t, "plan"), "d.png\n", "3 alt texts in 2 posts to change", "WARNING: 2 images")
	b.stdin = "y\n"
	out, errs := b.wrote(t, "apply", "--cards")
	contains(t, errs, "Change 5 alt texts in 3 posts")
	contains(t, out, "write 1: Post 1, 2 alt texts", "write 3: Post 3, 2 alt texts")
}

func TestHistoryAfterAPartialUndo(t *testing.T) {
	b, _ := newSite(t, func(b *blog) []string { return []string{b.post(1, "a.png", "b.png")} })
	b.accept(t)
	b.wrote(t, "apply", "--yes")
	var doc map[string]any
	decode(t, b.posts[0], &doc)
	written := doc["lexical"].(string)
	doc["lexical"] = strings.Replace(written, text, "Edited by hand", 1)
	b.posts[0] = stored(doc)
	b.wrote(t, "undo", "1", "--yes")
	contains(t, b.ok(t, "history"), "done, partly undone by 2")
	raw := b.ok(t, "history", "--json")
	contains(t, raw, `"undone_by": 2`, `"partly_undone": true`)
	// The hand edit is reverted, so the rest can be taken back too.
	decode(t, b.posts[0], &doc)
	doc["lexical"] = strings.Replace(doc["lexical"].(string), "Edited by hand", text, 1)
	b.posts[0] = stored(doc)
	out, _ := b.wrote(t, "undo", "1", "--yes")
	contains(t, out, "write 3: Post 1, 1 alt text")
	contains(t, b.ok(t, "history"), "done, undone by 3")
}

func TestAServerErrorLeavesTheOutcomeUnknown(t *testing.T) {
	b, _ := newSite(t, func(b *blog) []string { return []string{b.post(1, "a.png")} })
	b.accept(t)
	b.failPut, b.broken = id(1), true
	code, out, errs := b.run(t, "apply", "--yes")
	if code != 1 {
		t.Errorf("exit %d", code)
	}
	contains(t, out, "Outcome not known")
	contains(t, errs, "the stand-in refused; the outcome is not known")
}

func TestAnUndoOfUnknownOutcomeReopensTheSuggestions(t *testing.T) {
	b, _ := newSite(t, func(b *blog) []string { return []string{b.post(1, "a.png")} })
	b.accept(t)
	b.wrote(t, "apply", "--yes")
	b.failPut, b.broken = id(1), true
	code, _, errs := b.run(t, "undo", "1", "--yes")
	if code != 1 || !strings.Contains(errs, "outcome is not known") {
		t.Fatalf("exit %d, %q", code, errs)
	}
	// The site finishes later after all, and the suggestion is there to be reviewed.
	b.posts[0] = stored(b.article(1, "published", b.pictureNode("a.png")))
	b.ok(t, "refresh", "--full")
	contains(t, b.ok(t, "suggestions"), "1 open, 0 accepted")
}
