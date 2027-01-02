package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// These tests run suggest and suggestions against stand-ins for Ghost and Ollama.

const usable = "KIND: photo\nALT: Boats tied up in a small harbour"

// ollama is a stand-in for an Ollama server.
type ollama struct {
	mu sync.Mutex
	// answers are given in turn, and the last one again and again.
	answers []string
	// requests counts every request, and asked lists the model of each question.
	requests int
	asked    []string
}

func (o *ollama) seen() (requests int, asked []string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.requests, slices.Clone(o.asked)
}

func (o *ollama) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.requests++
	var body struct{ Model string }
	_ = json.NewDecoder(r.Body).Decode(&body)
	switch r.URL.Path {
	case "/api/tags":
		_, _ = io.WriteString(w, `{"models":[{"name":"seer:latest"},{"name":"other:latest"},{"name":"big:cloud"},{"name":"far:latest","remote_host":"https://example.com:443"}]}`)
	case "/api/show":
		_, _ = io.WriteString(w, `{"capabilities":["completion","vision"]}`)
	case "/api/chat":
		answer := o.answers[min(len(o.asked), len(o.answers)-1)]
		o.asked = append(o.asked, body.Model)
		_ = json.NewEncoder(w).Encode(map[string]any{"message": map[string]string{"role": "assistant", "content": answer}, "done": true})
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

// post is a post with an image in its text for each name. A name can be followed by "=" and an
// alt text.
func post(b *blog, id, status string, images ...string) string {
	var html strings.Builder
	for _, i := range images {
		name, alt, _ := strings.Cut(i, "=")
		fmt.Fprintf(&html, "<img src='%s/content/images/2026/10/%s' alt='%s'>", b.URL, name, alt)
	}
	return fmt.Sprintf(`{"id":"%[1]s","title":"Post %[1]s","url":"%[2]s/%[1]s/","status":"%[3]s","updated_at":"2026-10-12T08:30:00.000Z","html":"%[4]s"}`, id, b.URL, status, html.String())
}

// newSuggest is a refreshed blog with one published post that has the images, and a model.
func newSuggest(t *testing.T, images ...string) (*blog, *ollama) {
	t.Helper()
	var file bytes.Buffer
	if err := png.Encode(&file, image.NewRGBA(image.Rect(0, 0, 1, 1))); err != nil {
		t.Fatal(err)
	}
	b := newBlog(t)
	b.picture = file.Bytes()
	o := &ollama{answers: []string{usable}}
	s := httptest.NewServer(o)
	t.Cleanup(s.Close)
	b.ollama = s.URL
	b.posts = []string{post(b, "1", "published", images...)}
	b.ok(t, "refresh")
	return b, o
}

// suggest runs a suggest that must succeed, and returns its output.
func (b *blog) suggest(t *testing.T, args ...string) string {
	t.Helper()
	code, out, errs := b.run(t, append([]string{"suggest"}, args...)...)
	if code != 0 {
		t.Fatalf("suggest %v: exit %d, stderr %q", args, code, errs)
	}
	return out
}

type listed struct {
	Suggestions []struct {
		ID              int64
		State, Text, By string
		At              time.Time
		Use             struct {
			Image    string
			Document struct{ ID string }
		}
	}
}

func (b *blog) list(t *testing.T, args ...string) listed {
	t.Helper()
	var got listed
	decode(t, b.ok(t, append([]string{"suggestions", "--json"}, args...)...), &got)
	return got
}

type ran struct {
	Model         string
	Added         int
	DraftsLeftOut int `json:"drafts_left_out"`
	Failures      []struct {
		Error string
		Use   struct{ Image string }
	}
}

func TestSuggestNeedsAModel(t *testing.T) {
	b, o := newSuggest(t, "a.png")
	code, out, errs := b.run(t, "suggest")
	if code != 1 || out != "" {
		t.Errorf("exit %d, stdout %q", code, out)
	}
	contains(t, errs, "--model")
	if requests, _ := o.seen(); requests != 0 {
		t.Errorf("the model got %d requests", requests)
	}
}

func TestSuggestRemembersTheModel(t *testing.T) {
	b, o := newSuggest(t, "a.png", "b.png", "c.png")
	contains(t, b.suggest(t, "--model", "ollama/seer", "--limit", "1"), "1 new suggestion from ollama/seer")
	contains(t, b.suggest(t, "--limit", "1"), "from ollama/seer")
	b.suggest(t, "--model", "ollama/other", "--limit", "1")
	var got ran
	decode(t, b.suggest(t, "--json"), &got)
	if _, asked := o.seen(); !slices.Equal(asked, []string{"seer", "seer", "other"}) || got.Model != "ollama/other" {
		t.Errorf("asked %v, model %q", asked, got.Model)
	}
}

func TestSuggestLeavesDraftsOut(t *testing.T) {
	b, o := newSuggest(t, "a.png")
	b.posts = append(b.posts, post(b, "2", "draft", "b.png", "c.png"))
	b.ok(t, "refresh", "--full")

	out := b.suggest(t, "--model", "ollama/seer")
	contains(t, out, "1 new suggestion from", "2 places in drafts left out", "--drafts")
	var got ran
	decode(t, b.suggest(t, "--json"), &got)
	if _, asked := o.seen(); len(asked) != 1 || got.Added != 0 || got.DraftsLeftOut != 2 || got.Failures == nil {
		t.Errorf("asked %v, got %+v", asked, got)
	}

	code, out, errs := b.run(t, "suggest", "--drafts", "--model", "ollama/far")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errs)
	}
	contains(t, errs, "Images and the text around them, drafts included, are sent to Ollama's cloud.")
	contains(t, out, "2 new suggestions")
	if _, asked := o.seen(); len(asked) != 3 || strings.Contains(out, "left out") {
		t.Errorf("asked %v:\n%s", asked, out)
	}
}

func TestSuggestLeavesOutAPostThatIsNowADraft(t *testing.T) {
	b, o := newSuggest(t, "a.png")
	b.posts = []string{post(b, "1", "draft", "a.png")} // without a refresh
	code, out, errs := b.run(t, "suggest", "--model", "ollama/far")
	if _, asked := o.seen(); code != 0 || len(asked) != 0 || strings.Contains(errs, "sent to") {
		t.Errorf("exit %d, asked %v, stderr %q", code, asked, errs)
	}
	contains(t, out, "0 new suggestions", "1 place in drafts left out")
}

func TestSuggestLimit(t *testing.T) {
	b, o := newSuggest(t, "a.png", "b.png", "c.png")
	contains(t, b.suggest(t, "--model", "ollama/seer", "--limit", "2"), "2 new suggestions")
	if _, asked := o.seen(); len(asked) != 2 {
		t.Errorf("asked %d times", len(asked))
	}
	contains(t, b.suggest(t, "--limit", "2"), "1 new suggestion from")
}

func TestSuggestionsDecide(t *testing.T) {
	b, _ := newSuggest(t, "a.png", "b.png", "c.png")
	b.suggest(t, "--model", "ollama/seer")
	contains(t, b.ok(t, "suggestions"), "1  open, Post 1", "a.png", "Boats tied up", "suggested by ollama/seer", "3 open, 0 accepted, 0 rejected")
	got := b.list(t).Suggestions
	if len(got) != 3 || got[0].ID != 1 || got[0].State != "open" || got[0].By != "ollama/seer" || got[0].At.IsZero() || got[0].Use.Document.ID != "1" || !strings.HasSuffix(got[0].Use.Image, "/a.png") {
		t.Fatalf("got %+v", got)
	}

	contains(t, b.ok(t, "suggestions", "accept", "1"), "1  accepted")
	contains(t, b.ok(t, "suggestions", "reject", "2"), "2  rejected")
	contains(t, b.ok(t, "suggestions", "edit", "3", "  A\x07 red\n\u202eboat  "), "3  accepted", "A red boat", "suggested by you")
	got = b.list(t).Suggestions
	if got[0].State != "accepted" || got[0].By != "ollama/seer" || got[1].State != "rejected" || got[2].State != "accepted" || got[2].Text != "A red boat" || got[2].By != "you" {
		t.Errorf("got %+v", got)
	}
	contains(t, b.ok(t, "suggestions"), "0 open, 2 accepted, 1 rejected")

	// A decision answers with the suggestions it is about, also as JSON.
	got = b.list(t, "reject", "1", "3").Suggestions
	if len(got) != 2 || got[0].ID != 1 || got[0].State != "rejected" || got[1].ID != 3 || got[1].State != "rejected" {
		t.Errorf("got %+v", got)
	}
}

func TestSuggestionsRefuseAWrongDecision(t *testing.T) {
	b, _ := newSuggest(t, "a.png")
	b.suggest(t, "--model", "ollama/seer")
	before := b.ok(t, "suggestions")
	for _, tt := range []struct {
		args []string
		want string
	}{
		{[]string{"accept", "99"}, "no suggestion 99"},
		{[]string{"accept", "1", "99"}, "no suggestion 99"},
		{[]string{"reject", "99", "1"}, "no suggestion 99"},
		{[]string{"edit", "99", "A boat"}, "no suggestion 99"},
		{[]string{"edit", "1", strings.Repeat("é", 192)}, "192 characters"},
		{[]string{"edit", "1", "  "}, "no text"},
	} {
		code, out, errs := b.run(t, append([]string{"suggestions"}, tt.args...)...)
		if code != 1 || out != "" || !strings.Contains(errs, tt.want) {
			t.Errorf("%v: exit %d, stdout %q, stderr %q", tt.args, code, out, errs)
		}
		if after := b.ok(t, "suggestions"); after != before {
			t.Errorf("%v changed:\n%s", tt.args, after)
		}
	}
	b.ok(t, "suggestions", "edit", "1", strings.Repeat("é", 191))
}

func TestSuggestDoesNotAskAgain(t *testing.T) {
	b, o := newSuggest(t, "a.png", "b.png", "c.png")
	b.suggest(t, "--model", "ollama/seer")
	b.ok(t, "suggestions", "accept", "2")
	b.ok(t, "suggestions", "reject", "3")
	contains(t, b.suggest(t), "0 new suggestions")
	if _, asked := o.seen(); len(asked) != 3 {
		t.Errorf("asked %d times, want 3", len(asked))
	}
}

// An image used twice in one post is one place, whichever of its texts needs attention.
func TestSuggestImageTwiceInAPost(t *testing.T) {
	for name, images := range map[string][]string{
		"no text twice":      {"a.png", "a.png"},
		"weak, then no text": {"a.png=image", "a.png"},
		"good, then weak":    {"a.png=A boat at the quay", "a.png=image"},
		"good, then no text": {"a.png=A boat at the quay", "a.png"},
	} {
		t.Run(name, func(t *testing.T) {
			b, o := newSuggest(t, images...)
			contains(t, b.suggest(t, "--model", "ollama/seer"), "1 new suggestion from")
			if _, asked := o.seen(); len(asked) != 1 {
				t.Errorf("asked %d times", len(asked))
			}
		})
	}
}

func TestSuggestSaysWhereImagesGo(t *testing.T) {
	const notice = "Images and the text around them are sent to Ollama's cloud."
	for model, want := range map[string]int{"ollama/seer": 0, "ollama/far": 1, "ollama/big:cloud": 1} {
		b, _ := newSuggest(t, "a.png", "b.png")
		code, out, errs := b.run(t, "suggest", "--model", model, "--json")
		if code != 0 || strings.Count(errs, notice) != want || strings.Count(errs, "are sent to") != want {
			t.Errorf("%s: exit %d, stderr %q", model, code, errs)
		}
		contains(t, errs, "1 of 2: a.png", "2 of 2: b.png")
		var got ran
		decode(t, out, &got)
		if got.Added != 2 {
			t.Errorf("%s: got %+v", model, got)
		}
	}
}

func TestSuggestWithoutAUsableAnswer(t *testing.T) {
	const useless, notTried = "I cannot say.", "the rest was not tried"
	five := []string{"a.png", "b.png", "c.png", "d.png", "e.png"}
	for _, tt := range []struct {
		name          string
		images        []string
		answers       []string
		added, failed int
		stopped       bool
	}{
		{"every answer", five[:2], []string{useless}, 0, 2, false},
		{"three, and no more to try", five[:3], []string{useless}, 0, 3, false},
		{"three, with more to try", five, []string{useless}, 0, 3, true},
		{"three after a usable one", five, []string{usable, useless}, 1, 3, true},
	} {
		for _, asJSON := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, json %v", tt.name, asJSON), func(t *testing.T) {
				b, o := newSuggest(t, tt.images...)
				o.answers = tt.answers
				args := []string{"suggest", "--model", "ollama/seer"}
				if asJSON {
					args = append(args, "--json")
				}
				code, out, errs := b.run(t, args...)
				if code != 1 || strings.Contains(errs, notTried) != tt.stopped {
					t.Errorf("exit %d, stderr %q", code, errs)
				}
				// This would not be true after a usable answer.
				if tt.added > 0 && strings.Contains(errs, "no place got a suggestion") {
					t.Errorf("stderr %q", errs)
				}
				if !asJSON {
					contains(t, out, "No suggestion for "+tt.images[tt.added], "there is no text", fmt.Sprintf("%d new suggestion", tt.added))
					if n := strings.Count(out, "No suggestion for"); n != tt.failed {
						t.Errorf("%d failures printed:\n%s", n, out)
					}
					return
				}
				var got ran
				decode(t, out, &got)
				if got.Added != tt.added || len(got.Failures) != tt.failed || got.Failures[0].Error != "there is no text" || got.Failures[0].Use.Image == "" {
					t.Errorf("got %+v", got)
				}
			})
		}
	}
}

func TestSuggestNeedsAKey(t *testing.T) {
	b, _ := newSuggest(t, "a.png")
	for _, provider := range []string{"mistral", "openai", "gemini", "anthropic"} {
		code, out, errs := b.run(t, "suggest", "--model", provider+"/some-model")
		if code != 1 || out != "" {
			t.Errorf("exit %d, stdout %q", code, out)
		}
		contains(t, errs, strings.ToUpper(provider)+"_API_KEY")
	}
	// The choice was not saved.
	if code, _, errs := b.run(t, "suggest"); code != 1 || !strings.Contains(errs, "choose a model") {
		t.Errorf("exit %d, %q", code, errs)
	}
}

func TestSuggestMistakes(t *testing.T) {
	b, o := newSuggest(t, "a.png")
	for _, tt := range []struct {
		args []string
		want string
	}{
		{[]string{"suggestions", "nope"}, `unknown action "nope"`},
		{[]string{"suggestions", "accept"}, "needs a number"},
		{[]string{"suggestions", "accept", "one"}, `"one" is not the number`},
		{[]string{"suggestions", "reject", "1", "two"}, `"two" is not the number`},
		{[]string{"suggestions", "edit", "1"}, "a number and a text"},
		{[]string{"suggestions", "edit", "x", "A boat"}, `"x" is not the number`},
		{[]string{"suggest", "--model", "nope"}, `"nope"`},
		{[]string{"suggest", "--model", "other/x"}, "<provider>/<name>"},
		{[]string{"suggest", "--model", "ollama/"}, "<provider>/<name>"},
		{[]string{"suggest", "--limit", "-1"}, "negative"},
		{[]string{"suggest", "--limit", "x"}, "limit"},
		{[]string{"suggest", "extra"}, "extra"},
	} {
		code, out, errs := b.run(t, tt.args...)
		if code != 2 || out != "" || !strings.Contains(errs, tt.want) || !strings.Contains(errs, "Usage") {
			t.Errorf("%v: exit %d, stdout %q, stderr %q", tt.args, code, out, errs)
		}
	}
	if requests, _ := o.seen(); requests != 0 {
		t.Errorf("the model got %d requests", requests)
	}
}
