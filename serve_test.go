package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"
)

// These tests run `serve` and use it as a browser would, against stand-ins for Ghost and a model.

var mistralKey = "mistral-" + strings.Repeat("9z", 16)

// webApp is a running web app and a browser that has opened it.
type webApp struct {
	t           *testing.T
	base, token string
	client      *http.Client
	stop        context.CancelFunc
	ended       chan int
	once        sync.Once
	exit        int
	secrets     []string
}

// start runs serve, without opening a browser.
func start(t *testing.T, b *blog) *webApp {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	out, in := io.Pipe()
	var errs bytes.Buffer
	a := &webApp{t: t, stop: cancel, ended: make(chan int, 1), secrets: []string{contentKey, adminKey, strings.Repeat("ef", 32), mistralKey}}
	env := func(name string) string {
		if name == "MISTRAL_API_KEY" {
			return mistralKey
		}
		return b.env(name)
	}
	go func() {
		code := run(ctx, []string{"serve", "--no-open"}, env, strings.NewReader(""), in, &errs)
		_ = in.Close()
		a.ended <- code
	}()
	t.Cleanup(func() { a.close() })
	lines := bufio.NewScanner(out)
	for lines.Scan() {
		if i := strings.Index(lines.Text(), "http://"); i >= 0 {
			address, err := url.Parse(lines.Text()[i:])
			if err != nil {
				t.Fatal(err)
			}
			a.base, a.token = "http://"+address.Host, address.Query().Get("token")
			break
		}
	}
	go func() { _, _ = io.Copy(io.Discard, out) }()
	if a.base == "" {
		t.Fatalf("serve printed no address: exit %d, %s", a.close(), errs.String())
	}
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	a.client = &http.Client{Jar: jar, Timeout: 10 * time.Second}
	a.get("/?token=" + a.token)
	return a
}

// close stops the program as Ctrl-C does, and returns its exit code.
func (a *webApp) close() int {
	a.once.Do(func() {
		a.stop()
		select {
		case a.exit = <-a.ended:
		case <-time.After(20 * time.Second):
			a.t.Error("serve did not end")
		}
	})
	return a.exit
}

type answer struct {
	code   int
	body   string
	header http.Header
	path   string
}

var inline = regexp.MustCompile(`(?i)<script(\s[^>]*)?>\s*[^<\s]|<style|<[^>]*\s(style|on[a-z]+)\s*=`)

// do sends a request and checks what holds for every answer.
func (a *webApp) do(client *http.Client, req *http.Request) answer {
	a.t.Helper()
	res, err := client.Do(req)
	if err != nil {
		a.t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	data, err := io.ReadAll(res.Body)
	if err != nil {
		a.t.Fatal(err)
	}
	got := answer{res.StatusCode, string(data), res.Header, res.Request.URL.RequestURI()}
	for _, secret := range a.secrets {
		if strings.Contains(got.body+fmt.Sprint(got.header), secret) {
			a.t.Errorf("%s %s answered with a key", req.Method, req.URL.Path)
		}
	}
	csp := got.header.Get("Content-Security-Policy")
	if !strings.Contains(csp, "default-src 'none'") || strings.Contains(csp, "unsafe") || got.header.Get("Referrer-Policy") != "no-referrer" {
		a.t.Errorf("%s %s: CSP %q, referrer %q", req.Method, req.URL.Path, csp, got.header.Get("Referrer-Policy"))
	}
	if strings.HasPrefix(got.header.Get("Content-Type"), "text/html") && inline.MatchString(got.body) {
		a.t.Errorf("%s has inline script or style: %s", req.URL.Path, inline.FindString(got.body))
	}
	return got
}

func (a *webApp) request(method, path string, form url.Values) *http.Request {
	a.t.Helper()
	var body io.Reader = http.NoBody
	if form != nil {
		body = strings.NewReader(form.Encode())
	}
	req, err := http.NewRequestWithContext(a.t.Context(), method, a.base+path, body)
	if err != nil {
		a.t.Fatal(err)
	}
	if method == http.MethodPost {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	return req
}

func (a *webApp) get(path string) answer {
	a.t.Helper()
	return a.do(a.client, a.request(http.MethodGet, path, nil))
}

// post sends a form as a page of the app does, and follows the redirect.
func (a *webApp) post(path string, form url.Values) answer {
	a.t.Helper()
	req := a.request(http.MethodPost, path, form)
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	return a.do(a.client, req)
}

// page is a GET that must succeed.
func (a *webApp) page(path string, want ...string) string {
	a.t.Helper()
	got := a.get(path)
	if got.code != http.StatusOK {
		a.t.Fatalf("%s: %d\n%s", path, got.code, got.body)
	}
	contains(a.t, got.body, want...)
	return got.body
}

type workStatus struct {
	Kind, State, Line, File, Left string
	Running                       bool
	Done, Total, Added, Failed    int
	Failures                      []struct{ File, Reason string }
}

func (a *webApp) status() workStatus {
	a.t.Helper()
	var s workStatus
	if err := json.Unmarshal([]byte(a.get("/work/status").body), &s); err != nil {
		a.t.Fatal(err)
	}
	return s
}

// until waits for the work to be as wanted.
func (a *webApp) until(what string, ok func(workStatus) bool) workStatus {
	a.t.Helper()
	for range 500 {
		if s := a.status(); ok(s) {
			return s
		}
		time.Sleep(10 * time.Millisecond)
	}
	a.t.Fatalf("waited for %s, the work is %+v", what, a.status())
	return workStatus{}
}

func (a *webApp) finished() workStatus {
	a.t.Helper()
	return a.until("the end of the work", func(s workStatus) bool { return !s.Running })
}

func hidden(t *testing.T, body, name string) string {
	t.Helper()
	m := regexp.MustCompile(`name="` + name + `" value="([^"]*)"`).FindStringSubmatch(body)
	if m == nil {
		t.Fatalf("no field %s in:\n%s", name, body)
	}
	return m[1]
}

func TestServeLetsNobodyElseIn(t *testing.T) {
	b, _ := newSuggest(t, "a.png")
	a := start(t, b)
	u, err := url.Parse(a.base)
	if err != nil || u.Hostname() != "127.0.0.1" || len(a.token) < 20 {
		t.Fatalf("address %s, token %q", a.base, a.token)
	}
	stay := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

	first := a.do(stay, a.request(http.MethodGet, "/?token="+a.token, nil))
	cookie := first.header.Get("Set-Cookie")
	if first.code != http.StatusSeeOther || first.header.Get("Location") != "/" {
		t.Errorf("the token answers %d to %q", first.code, first.header.Get("Location"))
	}
	contains(t, cookie, "ghost-images-"+u.Port()+"="+a.token, "HttpOnly", "SameSite=Strict")
	if strings.Contains(cookie, "Secure") {
		t.Errorf("Safari drops a Secure cookie on http://127.0.0.1: %s", cookie)
	}

	for _, path := range []string{"/", "/review", "/work/status", "/assets/app.css", "/assets/app.js", "/nothing"} {
		if got := a.do(stay, a.request(http.MethodGet, path, nil)); got.code != http.StatusForbidden {
			t.Errorf("without a cookie %s answers %d", path, got.code)
		}
	}
	if got := a.do(stay, a.request(http.MethodGet, "/?token="+a.token+"x", nil)); got.code != http.StatusForbidden || got.header.Get("Set-Cookie") != "" {
		t.Errorf("a wrong token answers %d", got.code)
	}
	wrong := a.request(http.MethodGet, "/", nil)
	wrong.AddCookie(&http.Cookie{Name: "ghost-images-" + u.Port(), Value: "guess", HttpOnly: true, Secure: true, SameSite: http.SameSiteStrictMode})
	if got := a.do(stay, wrong); got.code != http.StatusForbidden {
		t.Errorf("a wrong cookie answers %d", got.code)
	}
	for _, host := range []string{"localhost:" + u.Port(), "evil.example:" + u.Port(), "127.0.0.1"} {
		req := a.request(http.MethodGet, "/", nil)
		req.Host = host
		if got := a.do(a.client, req); got.code != http.StatusForbidden {
			t.Errorf("Host %s with the cookie answers %d", host, got.code)
		}
	}

	form := url.Values{"i": {b.URL + "/content/images/2026/10/a.png"}, "on": {"1"}}
	for _, header := range []map[string]string{
		{"Sec-Fetch-Site": "cross-site"},
		{"Sec-Fetch-Site": "same-site"},
		{"Origin": "https://evil.example"},
	} {
		req := a.request(http.MethodPost, "/image/decorative", form)
		for name, value := range header {
			req.Header.Set(name, value)
		}
		if got := a.do(a.client, req); got.code != http.StatusForbidden {
			t.Errorf("a POST with %v answers %d", header, got.code)
		}
	}
	for _, path := range []string{"/image/decorative?on=1&i=" + url.QueryEscape(form.Get("i")), "/refresh/start", "/suggest/start?model=ollama/seer", "/work/stop", "/review/1?action=accept", "/audits/duplicates/check"} {
		a.get(path)
	}
	contains(t, b.ok(t, "decorative"), "No image is marked")
	contains(t, b.ok(t, "suggestions"), "0 open, 0 accepted")

	big := url.Values{"i": {strings.Repeat("a", 100_000)}}
	if got := a.post("/image/decorative", big); got.code != http.StatusRequestEntityTooLarge {
		t.Errorf("a large form answers %d", got.code)
	}
	if code := a.close(); code != 0 {
		t.Errorf("exit %d", code)
	}
}

func TestServeShowsHostileTextHarmlessly(t *testing.T) {
	b, o := newSuggest(t, "a.png")
	const evil = `\"><script>alert(1)</script>'`
	b.posts = []string{fmt.Sprintf(`{"id":"1","title":"%[1]s","url":"javascript:alert(2)","status":"published","updated_at":"2026-10-13T08:30:00.000Z","feature_image":"javascript:alert(3)","feature_image_alt":"%[1]s","html":"<figure><img src='%[2]s/content/images/2026/10/a.png' alt='&quot;&gt;&lt;script&gt;alert(4)&lt;/script&gt;'><figcaption>&lt;script&gt;alert(5)&lt;/script&gt;</figcaption></figure><img src='%[2]s/content/images/2026/10/b.png'>"}`, evil, b.URL)}
	o.answers = []string{`KIND: photo` + "\n" + `ALT: A "<script>alert(6)</script>" boat`}
	b.ok(t, "refresh")
	b.suggest(t, "--model", "ollama/seer")
	a := start(t, b)

	image := url.QueryEscape(b.URL + "/content/images/2026/10/a.png")
	for _, path := range []string{"/", "/?q=%22%3E%3Cscript%3E", "/image?i=" + image, "/image?i=javascript%3Aalert%283%29",
		"/audits/alt-text", "/audits/social-cards", "/audits/external-images", "/review", "/review/all"} {
		body := a.page(path)
		if strings.Contains(body, "<script>alert") || regexp.MustCompile(`(?i)(href|src|action|data-full|data-copy-from)\s*=\s*"\s*javascript:`).MatchString(body) {
			t.Errorf("%s is not harmless:\n%s", path, body)
		}
	}
}

func TestServeNeverShowsAKey(t *testing.T) {
	b, o := newSuggest(t, "a.png")
	secrets := adminKey + " " + strings.Repeat("ef", 32) + " " + mistralKey
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/chat" {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = fmt.Fprintf(w, `{"error":"bad key %s"}`, secrets)
			return
		}
		o.ServeHTTP(w, r)
	}))
	t.Cleanup(model.Close)
	b.ollama = model.URL
	a := start(t, b)
	a.post("/suggest/start", url.Values{"model": {"ollama/seer"}})
	if s := a.finished(); s.Failed != 1 || !strings.Contains(s.Failures[0].Reason, "bad key") {
		t.Errorf("got %+v", s)
	}
	a.page("/suggest/run", "bad key")

	b.failAll = secrets
	a.post("/refresh", nil)
	if s := a.finished(); s.State != "failed" {
		t.Errorf("got %+v", s)
	}
	a.page("/refresh")
}

func manyImages(n int) []string {
	names := make([]string, n)
	for i := range names {
		names[i] = fmt.Sprintf("p%03d.png=A good long description %d", i, i)
	}
	return names
}

func TestServeLibrary(t *testing.T) {
	images := manyImages(65)
	images = append(images, "quay.png", "deco.png", "name.png=IMG_1234.jpg")
	b, _ := newSuggest(t, images...)
	b.ok(t, "decorative", "deco.png")
	a := start(t, b)

	body := a.page("/", "68 images in 1 post", "Last refreshed", "Needs attention (2)", `loading="lazy"`, `referrerpolicy="no-referrer"`,
		"/content/images/size/w600/2026/10/p000.png", `alt="A good long description 0"`, "page=2")
	if n := strings.Count(body, `<img `); n != 60 {
		t.Errorf("%d pictures on the first page", n)
	}
	a.page("/?page=2", `alt="quay.png"`, "No alt")
	a.page("/", "Alt is filename")
	if body := a.page("/?filter=attention", "quay.png", "name.png"); strings.Count(body, `<img `) != 2 {
		t.Errorf("needs attention:\n%s", body)
	}
	if body := a.page("/?filter=decorative", "deco.png", "Decorative"); strings.Count(body, `<img `) != 1 {
		t.Errorf("decorative:\n%s", body)
	}
	if body := a.page("/?q=quay", "quay.png", `value="quay"`, "filter=attention&amp;q=quay"); strings.Count(body, `<img `) != 1 {
		t.Errorf("search:\n%s", body)
	}
	a.page("/?q=description", "page=2&amp;q=description")
	a.page("/?filter=unused", "in no post or page", "tag image", "author photo", "site logo", "theme")

	// With a key that does not see everything, nothing is called unused.
	b.key = contentKey
	b.ok(t, "refresh")
	if body := a.page("/?filter=unused", "cannot tell which images are unused"); strings.Contains(body, "<img ") {
		t.Errorf("unused images are listed:\n%s", body)
	}
}

func TestServeImage(t *testing.T) {
	b, _ := newSuggest(t, "quay.png", "desk.png=A desk by a window")
	b.suggest(t, "--model", "ollama/seer")
	a := start(t, b)
	address := b.URL + "/content/images/2026/10/quay.png"
	path := "/image?i=" + url.QueryEscape(address)
	a.page(path, address, "Copy address", "Post 1", "in the text", "no alt text", `href="`+b.URL+`/1/"`, "Boats tied up", "Mark as decorative")
	got := a.post("/image/decorative", url.Values{"i": {address}, "on": {"1"}})
	if got.code != http.StatusOK || got.path != path {
		t.Errorf("%d at %s", got.code, got.path)
	}
	contains(t, got.body, "Remove the decorative mark")
	contains(t, b.ok(t, "decorative"), "quay.png")
	a.post("/image/decorative", url.Values{"i": {address}, "on": {"0"}})
	contains(t, b.ok(t, "decorative"), "No image is marked")
	for _, path := range []string{"/image?i=nothing", "/image", "/nothing", "/audits/nothing"} {
		if got := a.get(path); got.code != http.StatusNotFound {
			t.Errorf("%s answers %d", path, got.code)
		}
	}
}

func TestServeAudits(t *testing.T) {
	b := newBlog(t)
	other := strings.Replace(b.URL, "127.0.0.1", "localhost", 1)
	loads, missing, external := b.URL+"/content/images/barn_o.jpg", b.URL+"/content/images/lost.jpg", other+"/photos/barn_o.jpg"
	b.posts = []string{fmt.Sprintf(`{"id":"1","title":"Harbour","url":"%s/harbour/","status":"published","updated_at":"2026-10-12T08:30:00.000Z","feature_image":"%s","html":"<img src='%s'><img src='%s'>"}`, b.URL, loads, missing, external)}
	b.ok(t, "refresh")
	a := start(t, b)

	a.page("/audits", "3 of 3 places", "0 of 1 post", "1 of 3 images", "Not checked yet", "Check")
	a.page("/audits/alt-text", "no alt text", "Harbour", "lost.jpg", "3 of 3 places need attention")
	a.page("/audits/social-cards", "0 of 1 post")
	a.page("/audits/external-images", external, "localhost", "Harbour")
	a.page("/audits/broken-images", "Not checked yet")

	got := a.post("/audits/broken-images/check", nil)
	if got.code != http.StatusOK || got.path != "/audits/broken-images" {
		t.Fatalf("%d at %s", got.code, got.path)
	}
	a.finished()
	body := a.page("/audits/broken-images", missing, "the server answered 404", "Broken: 1 of 3 images", "Could not be checked: 0", "Checked 20")
	if strings.Contains(body, external) {
		t.Errorf("an image that loads is listed:\n%s", body)
	}
	a.page("/audits", "1 broken")

	a.post("/audits/duplicates/check", nil)
	a.finished()
	a.page("/audits/duplicates", "Same file, uploaded more than once", loads, external, "1 group of the same file")
}

func TestServeReview(t *testing.T) {
	b, _ := newSuggest(t, "a.png", "b.png", "c.png")
	b.suggest(t, "--model", "ollama/seer")
	a := start(t, b)

	a.page("/review", "a.png", "Post 1", "in the text", "ollama/seer", "Boats tied up in a small harbour", "3 open, 0 accepted, 0 rejected",
		`data-limit="191"`, `data-key="a"`, `data-key="r"`, `data-key="s"`, "Nothing is changed on your site", "GHOST_IMAGES_WRITE=1 ghost-images apply")
	got := a.post("/review/1", url.Values{"action": {"accept"}, "text": {"Boats tied up in a small harbour"}})
	contains(t, got.body, "b.png", "2 open, 1 accepted")
	if got.path != "/review?id=2" {
		t.Errorf("after accepting, at %s", got.path)
	}

	long := strings.Repeat("é", 192)
	got = a.post("/review/2", url.Values{"action": {"edit"}, "text": {long}})
	if got.code != http.StatusUnprocessableEntity {
		t.Errorf("a long text answers %d", got.code)
	}
	contains(t, got.body, long, "192 characters", "b.png")
	contains(t, b.ok(t, "suggestions"), "2 open, 1 accepted")

	a.post("/review/2", url.Values{"action": {"edit"}, "text": {"A red boat"}})
	a.post("/review/3", url.Values{"action": {"reject"}})
	contains(t, b.ok(t, "suggestions"), "A red boat", "suggested by you", "0 open, 2 accepted, 1 rejected")
	a.page("/review", "Nothing is open to review")
	a.page("/review/all", "A red boat", "accepted", "rejected")

	got = a.post("/review/3", url.Values{"action": {"accept"}, "from": {"all"}})
	if got.path != "/review/all" {
		t.Errorf("at %s", got.path)
	}
	contains(t, b.ok(t, "suggestions"), "0 open, 3 accepted")
	a.page("/review?id=2", `href="/review?id=1"`, "A red boat")
	if got := a.post("/review/99", url.Values{"action": {"accept"}}); got.code != http.StatusNotFound {
		t.Errorf("a suggestion that does not exist answers %d", got.code)
	}
}

// slow is a model server that answers a question only when it is let through.
type slow struct {
	*ollama
	gate, end chan struct{}
}

func (s *slow) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/api/chat" {
		data, _ := io.ReadAll(r.Body)
		r.Body = io.NopCloser(bytes.NewReader(data))
		select {
		case <-s.gate:
		case <-r.Context().Done():
			return
		case <-s.end:
			return
		}
	}
	s.ollama.ServeHTTP(w, r)
}

func newSlow(t *testing.T, images ...string) (*blog, *slow) {
	t.Helper()
	b, o := newSuggest(t, images...)
	s := &slow{o, make(chan struct{}), make(chan struct{})}
	server := httptest.NewServer(s)
	t.Cleanup(server.Close)
	t.Cleanup(func() { close(s.end) })
	b.ollama = server.URL
	return b, s
}

func TestServeSuggests(t *testing.T) {
	b, s := newSlow(t, "a.png", "b.svg", "c.png", "d.png")
	b.posts = append(b.posts, post(b, "2", "draft", "e.png"))
	b.ok(t, "refresh", "--full")
	a := start(t, b)

	a.page("/review", "no suggestions", `href="/suggest"`)
	a.page("/suggest", `name="model" value=""`, `name="drafts"`, `name="limit"`)
	a.page("/suggest/confirm?model=ollama/far", "4 places", "ollama/far", "are sent to Ollama&#39;s cloud", "1 place in drafts", "Start")
	a.page("/suggest/confirm?model=ollama/far&drafts=1&limit=2", "2 places", "drafts included")
	a.page("/suggest/confirm?model=ollama/seer", "stay on this computer")
	for _, q := range []string{"", "model=gemma", "model=ollama/seer&limit=-1", "model=ollama/seer&limit=x", "model=ollama/missing"} {
		if got := a.get("/suggest/confirm?" + q); got.code != http.StatusUnprocessableEntity {
			t.Errorf("%q answers %d", q, got.code)
		}
	}
	contains(t, b.ok(t, "suggestions"), "0 open")
	a.page("/suggest", `name="model" value=""`) // asking how many does not remember the model

	got := a.post("/suggest/start", url.Values{"model": {"ollama/seer"}})
	if got.code != http.StatusOK || got.path != "/suggest/run" {
		t.Fatalf("%d at %s", got.code, got.path)
	}
	st := a.until("the first question", func(s workStatus) bool { return s.Total == 4 })
	if !st.Running || st.Done != 0 || st.File != "a.png" || st.Left != "" || st.Kind != "suggestions" {
		t.Errorf("got %+v", st)
	}
	// A page opened in the middle shows where the run is, and so does every other page.
	s.gate <- struct{}{}
	st = a.until("the third question", func(s workStatus) bool { return s.Done == 2 })
	if st.File != "c.png" || st.Added != 1 || st.Failed != 1 || len(st.Failures) != 1 || st.Failures[0].File != "b.svg" {
		t.Errorf("got %+v", st)
	}
	a.page("/suggest/run", "2 of 4", "c.png", "<progress", `value="2"`, `max="4"`, "b.svg", "only JPEG", "Stop", `<noscript><meta http-equiv="refresh"`)
	a.page("/", "Asking for suggestions", "2 of 4", `href="/suggest/run"`)
	a.page("/review", "a.png", "Boats tied up")

	// One thing at a time.
	for _, path := range []string{"/suggest/start", "/refresh", "/audits/duplicates/check", "/audits/broken-images/check"} {
		got := a.post(path, url.Values{"model": {"ollama/seer"}})
		if got.code != http.StatusConflict {
			t.Errorf("%s while a run goes on answers %d", path, got.code)
		}
		contains(t, got.body, "Asking for suggestions", "one thing at a time")
	}

	a.post("/work/stop", url.Values{"id": {hidden(t, a.page("/suggest/run"), "id")}})
	st = a.finished()
	if st.State != "stopped" || st.Added != 1 || st.Failed != 1 {
		t.Errorf("got %+v", st)
	}
	a.page("/suggest/run", "Stopped", "data-added>1</span> new suggestion.", "b.svg", "only JPEG")
	contains(t, b.ok(t, "suggestions"), "1 open")

	// The next run goes on from there, and remembers the model.
	a.page("/suggest", `name="model" value="ollama/seer"`)
	a.page("/suggest/confirm?model=", "3 places")
	close(s.gate)
	a.post("/suggest/start", url.Values{"model": {"ollama/seer"}})
	st = a.finished()
	if st.State != "done" || st.Done != 3 || st.Total != 3 || st.Added != 2 || st.Failed != 1 {
		t.Errorf("got %+v", st)
	}
	a.page("/suggest/run", "data-added>2</span> new suggestions.", "1 place in drafts left out")
}

func TestServeSaysThatTheModelKeptFailing(t *testing.T) {
	b, o := newSuggest(t, "a.png", "b.png", "c.png", "d.png", "e.png")
	o.answers = []string{"no idea"}
	a := start(t, b)
	a.post("/suggest/start", url.Values{"model": {"ollama/seer"}})
	st := a.finished()
	if st.Failed != 3 || st.Added != 0 {
		t.Errorf("got %+v", st)
	}
	a.page("/suggest/run", "failed several times in a row", "a.png", "c.png")
}

func TestServeStartsWithoutAnIndex(t *testing.T) {
	b := newBlog(t, first)
	a := start(t, b)
	for _, path := range []string{"/", "/audits", "/audits/alt-text", "/review", "/review/all", "/suggest", "/image?i=x"} {
		a.page(path, "not read your site yet", `action="/refresh"`)
	}
	got := a.post("/refresh", nil)
	if got.code != http.StatusOK || got.path != "/refresh" {
		t.Fatalf("%d at %s", got.code, got.path)
	}
	a.finished()
	a.page("/refresh", "1 added, 0 updated, 0 removed, 0 unchanged")
	a.page("/", "2 images in 1 post")
	a.page("/review", "no suggestions")
}

func TestServeEndsWhileItWorks(t *testing.T) {
	b, _ := newSlow(t, "a.png")
	a := start(t, b)
	a.post("/suggest/start", url.Values{"model": {"ollama/seer"}})
	a.until("the question", func(s workStatus) bool { return s.Total == 1 })
	began := time.Now()
	if code := a.close(); code != 0 || time.Since(began) > 10*time.Second {
		t.Errorf("exit %d after %s", code, time.Since(began))
	}
}

func TestServeRefusesAWrongCommandLine(t *testing.T) {
	b := newBlog(t)
	for _, args := range [][]string{{"serve", "--port", "-1"}, {"serve", "--port", "70000"}, {"serve", "x"}} {
		if code, _, _ := b.run(t, args...); code != 2 {
			t.Errorf("%v: exit %d", args, code)
		}
	}
	contains(t, b.ok(t, "help"), "serve [--port <n>] [--no-open]")
	// A wrong setting is said at the start, and not on a page.
	var out, errs strings.Builder
	code := run(t.Context(), []string{"serve", "--no-open"}, func(string) string { return "" }, strings.NewReader(""), &out, &errs)
	if code != 1 || out.Len() != 0 || !strings.Contains(errs.String(), "GHOST_IMAGES_URL") {
		t.Errorf("exit %d, stdout %q, stderr %q", code, out.String(), errs.String())
	}
}
