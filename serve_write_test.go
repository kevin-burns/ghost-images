package main

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

// These tests write to the stand-in for Ghost from the web app.

// changes opens the Changes page and waits until the posts have been read.
func (a *webApp) changes(want ...string) string {
	a.t.Helper()
	a.page("/changes")
	a.finished()
	return a.page("/changes", want...)
}

// write confirms the plan that is shown, and waits for the end of the run.
func (a *webApp) write() workStatus {
	a.t.Helper()
	got := a.post("/changes/write", url.Values{"plan": {hidden(a.t, a.page("/changes/confirm"), "plan")}})
	if got.code != http.StatusOK || !strings.HasPrefix(got.path, "/changes") {
		a.t.Fatalf("%d at %s\n%s", got.code, got.path, got.body)
	}
	return a.finished()
}

func lacks(t *testing.T, got string, unwanted ...string) {
	t.Helper()
	for _, u := range unwanted {
		if strings.Contains(got, u) {
			t.Errorf("has %q:\n%s", u, got)
		}
	}
}

func TestServeCannotWriteUnlessAllowed(t *testing.T) {
	b, _ := newSite(t, threePosts)
	b.accept(t)
	b.wrote(t, "apply", "--yes")
	b.posts = append(b.posts, b.post(4, "d.png"))
	b.ok(t, "refresh")
	b.accept(t)
	before := b.writes.Load()
	// ALTSHEET_WRITE=1 is for the commands. The app needs its own word.
	a := start(t, b)
	lacks(t, a.changes("Read-only", "1 new alt text for 1 post", text, "altsheet serve --write"), "Write 1 alt text", "Writing is allowed")
	lacks(t, a.page("/history", "Post 1"), "Undo")
	for _, path := range []string{"/changes/write", "/history/1/undo"} {
		if got := a.post(path, url.Values{"plan": {"x"}}); got.code != http.StatusNotFound && got.code != http.StatusMethodNotAllowed {
			t.Errorf("POST %s answers %d", path, got.code)
		}
	}
	for _, path := range []string{"/changes/confirm", "/history/1/undo"} {
		if got := a.get(path); got.code != http.StatusNotFound {
			t.Errorf("GET %s answers %d", path, got.code)
		}
	}
	if b.writes.Load() != before {
		t.Error("the site was written to")
	}
}

func TestServeWritesWithItsOwnPermission(t *testing.T) {
	b, _ := newSite(t, func(b *blog) []string {
		return []string{b.post(1, "a.png", "b.png"), stored(b.article(2, "draft", b.pictureNode("c.png")))}
	})
	b.pages = []string{b.post(3, "d.png")}
	b.ok(t, "refresh", "--full")
	b.accept(t)
	b.write = ""
	before := b.writes.Load()
	a := start(t, b, "--write")

	a.page("/", "Writing is allowed", "until you confirm it", `href="`+a.prefix+`/changes"`)
	a.changes("4 new alt texts for 2 posts and 1 page", "Post 1", "No alt text", text, "Write 4 alt texts", "a.png", ">draft<", `href="`+a.prefix+`/review?id=1"`)
	body := a.page("/changes/confirm", "Write 4 alt texts to 2 posts and 1 page?", "2 of the 3 are published", "Do not edit these posts in Ghost")
	if b.writes.Load() != before {
		t.Fatal("something was written before the confirmation")
	}
	// A write needs the plan that was shown.
	for _, plan := range []string{"", "x"} {
		a.post("/changes/write", url.Values{"plan": {plan}})
		a.finished()
		if b.writes.Load() != before {
			t.Fatalf("plan %q was written", plan)
		}
	}
	hidden(t, body, "plan")
	a.changes()
	if st := a.write(); st.State != "done" || st.Kind != "writing" || st.Done != 3 || st.Total != 3 {
		t.Errorf("got %+v", st)
	}
	a.page("/changes/run", "4 alt texts written to 2 posts and 1 page", "Post 1", `href="`+a.prefix+`/history/1/undo"`)
	for _, doc := range []string{b.posts[0], b.posts[1], b.pages[0]} {
		contains(t, doc, text)
	}
	// The index has been refreshed, so there is nothing left to do.
	a.page("/changes", "Nothing to write")
	a.page("/history", "Written", "Post 1", time.Now().Format("2006-01-02"), "/history/1/copy")
}

func TestServeShowsTheNewPlanIfItChanged(t *testing.T) {
	b, _ := newSite(t, threePosts)
	b.accept(t)
	a := start(t, b, "--write")
	a.changes("3 new alt texts for 3 posts")
	plan := hidden(t, a.page("/changes/confirm"), "plan")
	before := b.writes.Load()
	b.posts[1] = strings.Replace(b.posts[1], edited, "2026-10-12T09:00:00.000Z", 1)
	got := a.post("/changes/write", url.Values{"plan": {plan}})
	if got.code != http.StatusOK {
		t.Fatalf("%d\n%s", got.code, got.body)
	}
	a.finished()
	if b.writes.Load() != before {
		t.Error("a plan that changed was written")
	}
	body := a.page("/changes", "Nothing was written, because the plan has changed", "2 new alt texts for 2 posts", "Post 2", "has changed since the last refresh", "Refresh")
	// The notice is over once the owner goes on.
	a.page("/changes/confirm")
	lacks(t, a.page("/changes"), "Nothing was written")
	// Also a decision that was taken back counts.
	lacks(t, body, "3 new alt texts")
	plan = hidden(t, a.page("/changes/confirm"), "plan")
	b.ok(t, "suggestions", "reject", "1")
	a.post("/changes/write", url.Values{"plan": {plan}})
	a.finished()
	if b.writes.Load() != before {
		t.Error("a rejected text was written")
	}
	a.page("/changes", "Nothing was written", "1 new alt text for 1 post")
}

func TestServeLeavesOutUntilAsked(t *testing.T) {
	b, _ := newSite(t, func(b *blog) []string {
		return []string{b.post(1, "a.png=a.png"), stored(b.article(2, "published", b.htmlCard("b.png"))), b.post(3, "c.png")}
	})
	b.accept(t)
	a := start(t, b, "--write")
	a.changes("1 new alt text for 1 post", "2 alt texts left out", "weak alt text already", "Replace weak alt texts too", "HTML or Markdown card", "Change alt texts in cards too")
	ask := func(name, on string) {
		if got := a.post("/changes/options", url.Values{"option": {name}, "on": {on}}); got.code != http.StatusOK {
			t.Fatalf("%s: %d", name, got.code)
		}
		a.finished()
	}
	ask("replace", "1")
	a.page("/changes", "2 new alt texts for 2 posts", "<del>a.png</del>", "Keep weak alt texts")
	ask("cards", "1")
	a.page("/changes", "3 new alt texts for 3 posts", "in a card", "Leave cards alone")
	ask("replace", "0")
	a.page("/changes", "2 new alt texts for 2 posts")
	if st := a.write(); st.State != "done" {
		t.Errorf("got %+v", st)
	}
	contains(t, b.posts[1], text)
	lacks(t, b.posts[0], text)
	// The permission was for that run.
	a.changes("Replace weak alt texts too")
}

// gate lets each write through one at a time.
func gate(b *blog) (at chan string, pass chan struct{}) {
	at, pass = make(chan string, 9), make(chan struct{})
	b.onPut = func(id string) {
		at <- id
		<-pass
	}
	return at, pass
}

func TestServeStopsBetweenTwoPosts(t *testing.T) {
	b, _ := newSite(t, threePosts)
	b.accept(t)
	at, pass := gate(b)
	a := start(t, b, "--write")
	a.changes()
	a.post("/changes/write", url.Values{"plan": {hidden(t, a.page("/changes/confirm"), "plan")}})
	<-at
	lacks(t, a.page("/history", "Being written now"), "Not known", "/history/1/undo")
	body := a.page("/changes/run", "0 of 3", "Post 1", "is writing to your site now", ">Stop<", "until the current post is finished")
	a.page("/changes", "is going on")
	if got := a.post("/refresh", nil); got.code != http.StatusConflict {
		t.Errorf("a refresh during a run answers %d", got.code)
	}
	a.post("/work/stop", url.Values{"id": {hidden(t, body, "id")}})
	pass <- struct{}{}
	st := a.finished()
	if st.State != "stopped" {
		t.Errorf("got %+v", st)
	}
	a.page("/changes/run", "Stopped. 1 alt text written to 1 post", "Not reached", "Post 2", "Post 3", "See the changes again")
	contains(t, b.posts[0], text)
	lacks(t, b.posts[1]+b.posts[2], text)
	// The index knows about the one write.
	b.onPut = nil
	a.changes("2 new alt texts for 2 posts")
}

func TestServeFinishesAWriteBeforeItEnds(t *testing.T) {
	b, _ := newSite(t, threePosts)
	b.accept(t)
	at, pass := gate(b)
	a := start(t, b, "--write")
	a.changes()
	a.post("/changes/write", url.Values{"plan": {hidden(t, a.page("/changes/confirm"), "plan")}})
	<-at
	go func() {
		time.Sleep(5500 * time.Millisecond) // longer than other work gets to end
		pass <- struct{}{}
	}()
	if code := a.close(); code != 0 {
		t.Errorf("exit %d", code)
	}
	out := b.ok(t, "history")
	contains(t, out, "done")
	lacks(t, out, "not known", "Post 2")
	contains(t, a.errs.String(), "Finishing the post")
	// The index has the write too, so the plan does not take the post for one that was edited.
	lacks(t, b.ok(t, "plan"), "Post 1")
}

func TestServeSaysWhatIsNotKnown(t *testing.T) {
	b, _ := newSite(t, threePosts)
	b.accept(t)
	b.failPut, b.broken = id(2), true
	a := start(t, b, "--write")
	a.changes()
	if st := a.write(); st.State != "failed" {
		t.Errorf("got %+v", st)
	}
	a.page("/changes/run", "The run stopped at a problem", "1 alt text written to 1 post", "Not known", "Post 2", "Not reached", "Post 3", "/history/2/copy")
	a.page("/history", "Not known")
}

func TestServeSaysThatAWriteFailed(t *testing.T) {
	b, _ := newSite(t, threePosts)
	b.accept(t)
	b.failPut = id(1)
	a := start(t, b, "--write")
	a.changes()
	a.write()
	lacks(t, a.page("/changes/run", "The run stopped at a problem", "the write failed", "Nothing was written", "Not reached"), "Not known")
	lacks(t, a.page("/history", "Failed"), "/history/1/undo")
}

func TestServeUndoes(t *testing.T) {
	b, _ := newSite(t, func(b *blog) []string { return []string{b.post(1, "a.png", "b.png")} })
	b.accept(t)
	a := start(t, b, "--write")
	a.changes()
	a.write()
	before := b.writes.Load()
	// Somebody changes one of the two texts.
	var doc map[string]any
	decode(t, b.posts[0], &doc)
	doc["lexical"] = strings.Replace(field(b.posts[0], "lexical"), text, "Mine", 1)
	b.posts[0] = stored(doc)
	body := a.page("/history/1/undo", "Undo write 1?", "Goes back", "<del>"+text+"</del>", "Stays as it is", "no longer the one that was written", "Put 1 old alt text back")
	if b.writes.Load() != before {
		t.Fatal("looking at an undo wrote something")
	}
	a.post("/history/1/undo", url.Values{"plan": {"x"}})
	a.finished()
	if b.writes.Load() != before {
		t.Fatal("an undo that was not shown was made")
	}
	a.post("/history/1/undo", url.Values{"plan": {hidden(t, body, "plan")}})
	if st := a.finished(); st.State != "done" {
		t.Errorf("got %+v", st)
	}
	a.page("/changes/run", "Write 1 taken back", "1 old alt text")
	lacks(t, b.posts[0], text)
	contains(t, b.posts[0], "Mine")
	a.page("/history", "Undoes write 1", "Partly undone by write 2")
	a.page("/review", "left to review") // the suggestion is open again
	if got := a.get("/history/99/undo"); got.code != http.StatusNotFound {
		t.Errorf("an unknown write answers %d", got.code)
	}
}

func TestServeUndoWithAnUnknownOutcome(t *testing.T) {
	b, _ := newSite(t, func(b *blog) []string { return []string{b.post(1, "a.png")} })
	b.accept(t)
	b.wrote(t, "apply", "--yes")
	b.failPut, b.broken = id(1), true
	a := start(t, b, "--write")
	a.post("/history/1/undo", url.Values{"plan": {hidden(t, a.page("/history/1/undo"), "plan")}})
	a.finished()
	lacks(t, a.page("/changes/run", "Not known", "the old texts were not there", "History"), "the new texts were not there")
}

func TestServeConfirmsDrafts(t *testing.T) {
	b, _ := newSite(t, func(b *blog) []string { return []string{stored(b.article(1, "draft", b.pictureNode("a.png")))} })
	b.accept(t)
	a := start(t, b, "--write")
	a.changes()
	lacks(t, a.page("/changes/confirm", "not published"), "visitors")
}

func TestServeShowsTheCopy(t *testing.T) {
	b, _ := newSite(t, func(b *blog) []string { return []string{b.post(1, "a.png")} })
	was := b.ok(t, "where-used", "a.png")
	b.accept(t)
	b.wrote(t, "apply", "--yes")
	a := start(t, b)
	got := a.get("/history/1/copy")
	if got.code != http.StatusOK || !strings.HasPrefix(got.header.Get("Content-Type"), "text/plain") || got.body != b.ok(t, "history", "copy", "1") {
		t.Errorf("%d %s\n%s (%s)", got.code, got.header.Get("Content-Type"), got.body, was)
	}
	for _, path := range []string{"/history/9/copy", "/history/x/copy"} {
		if got := a.get(path); got.code != http.StatusNotFound {
			t.Errorf("%s answers %d", path, got.code)
		}
	}
}

func TestServeSaysWhyItCannotPlan(t *testing.T) {
	b, _ := newSite(t, threePosts)
	b.accept(t)
	a := start(t, b, "--write")
	b.failAll = "no luck with " + adminKey
	a.changes("no luck", "Read the posts again")
	b.failAll = ""
	a.post("/changes/read", nil)
	a.finished()
	a.page("/changes", "3 new alt texts for 3 posts")
}

func TestServeSaysWhyARunDidNotBegin(t *testing.T) {
	b, _ := newSite(t, threePosts)
	b.accept(t)
	a := start(t, b, "--write")
	a.changes()
	plan := hidden(t, a.page("/changes/confirm"), "plan")
	before := b.writes.Load()
	b.failAll = "no luck with " + adminKey
	a.post("/changes/write", url.Values{"plan": {plan}})
	if st := a.finished(); st.State != "failed" {
		t.Errorf("got %+v", st)
	}
	a.page("/changes/run", "The run stopped at a problem", "Nothing was written", "no luck")
	if b.writes.Load() != before {
		t.Error("something was written")
	}
}

func TestServeWriteNeedsAKeyThatCanWrite(t *testing.T) {
	b, _ := newSite(t, threePosts)
	b.key = contentKey
	code, out, errs := b.run(t, "serve", "--write")
	if code != 1 || out != "" || !strings.Contains(errs, "Admin API key") {
		t.Errorf("exit %d, %q, %q", code, out, errs)
	}
}

func TestServeWriteIsOnlyForTheApp(t *testing.T) {
	b, _ := newSite(t, threePosts)
	b.accept(t)
	a := start(t, b, "--write")
	// Another site cannot press the button.
	req := a.request(http.MethodPost, "/changes/write", url.Values{"plan": {"x"}})
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	if got := a.do(stay, req); got.code != http.StatusForbidden {
		t.Errorf("a cross-site write answers %d", got.code)
	}
	for _, path := range []string{"/changes", "/changes/confirm", "/changes/run", "/history"} {
		body := a.changes()
		if path != "/changes" {
			body = a.get(path).body
		}
		for _, m := range addressAttribute.FindAllStringSubmatch(body, -1) {
			if !strings.HasPrefix(m[2], a.prefix+"/") && !strings.HasPrefix(m[2], "#") && !strings.HasPrefix(m[2], "http") {
				t.Errorf("%s leads out of the code: %s", path, m[2])
			}
		}
	}
}

func TestServeManyChangesHavePages(t *testing.T) {
	b, _ := newSite(t, func(b *blog) []string {
		var out []string
		for i := range 61 {
			out = append(out, b.post(i+1, fmt.Sprintf("p%d.png", i+1)))
		}
		return out
	})
	b.accept(t)
	a := start(t, b, "--write")
	a.changes("61 new alt texts for 61 posts", "Page 1 of 2")
	if body := a.page("/changes?page=2", "Page 2 of 2"); strings.Count(body, `class="panel post"`) != 1 {
		t.Errorf("the second page does not hold the one post that is left:\n%s", body)
	}
}
