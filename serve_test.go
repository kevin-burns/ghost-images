package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"net/http"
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
	t *testing.T
	// base is the address that was printed, without its last slash, and prefix is its path: the
	// code that lets this browser in.
	base, code, prefix string
	client             *http.Client
	stop               context.CancelFunc
	ended              chan int
	once               sync.Once
	exit               int
	// errs is what was printed as an error. It is read after close.
	errs    *bytes.Buffer
	secrets []string
}

// start runs serve and reads the address it prints.
func start(t *testing.T, b *blog, flags ...string) *webApp {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	out, in := io.Pipe()
	var errs bytes.Buffer
	a := &webApp{t: t, errs: &errs, stop: cancel, ended: make(chan int, 1), secrets: []string{contentKey, adminKey, strings.Repeat("ef", 32), mistralKey}}
	env := func(name string) string {
		if name == "MISTRAL_API_KEY" {
			return mistralKey
		}
		return b.env(name)
	}
	go func() {
		code := run(ctx, append([]string{"serve"}, flags...), env, strings.NewReader(""), in, &errs)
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
			a.code = strings.Trim(address.Path, "/")
			a.prefix = "/" + a.code
			a.base = "http://" + address.Host + a.prefix
			break
		}
	}
	go func() { _, _ = io.Copy(io.Discard, out) }()
	if a.base == "" {
		t.Fatalf("serve printed no address: exit %d, %s", a.close(), errs.String())
	}
	a.client = &http.Client{Timeout: 10 * time.Second}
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
	got := answer{res.StatusCode, string(data), res.Header, strings.TrimPrefix(res.Request.URL.RequestURI(), a.prefix)}
	if f := res.Request.URL.Fragment; f != "" {
		got.path += "#" + f
	}
	for _, secret := range a.secrets {
		if strings.Contains(got.body+fmt.Sprint(got.header), secret) {
			a.t.Errorf("%s %s answered with a key", req.Method, req.URL.Path)
		}
	}
	csp := got.header.Get("Content-Security-Policy")
	const policy = "default-src 'none'; script-src 'self'; style-src 'self'; img-src http: https:; connect-src 'self'; form-action 'self'; base-uri 'none'; frame-ancestors 'none'"
	if csp != policy || got.header.Get("Referrer-Policy") != "no-referrer" || got.header.Get("Cache-Control") != "no-store" {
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

var stay = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

func TestServeLetsNobodyElseIn(t *testing.T) {
	b, _ := newSuggest(t, "a.png")
	a := start(t, b)
	u, err := url.Parse(a.base)
	if err != nil || u.Hostname() != "127.0.0.1" || len(a.code) < 20 {
		t.Fatalf("address %s", a.base)
	}
	if other := start(t, b); other.code == a.code {
		t.Error("two launches have the same code")
	}
	ask := func(method, path string) answer {
		t.Helper()
		req, err := http.NewRequestWithContext(t.Context(), method, "http://"+u.Host+path, http.NoBody)
		if err != nil {
			t.Fatal(err)
		}
		return a.do(stay, req)
	}
	// Without the code and with a wrong one the answer is the same.
	refused := ask(http.MethodGet, "/")
	for _, path := range []string{"/", "/review", "/work/status", "/assets/app.css", "/assets/app.js", "/nothing",
		"/" + a.code + "x/", "/x" + a.code + "/", "/" + a.code[1:] + "/review", "/wrong/assets/app.js", "/?token=" + a.code, "//" + a.code + "/"} {
		for _, method := range []string{http.MethodGet, http.MethodPost} {
			if got := ask(method, path); got.code != http.StatusForbidden || got.body != refused.body || got.header.Get("Set-Cookie") != "" {
				t.Errorf("%s %s answers %d %q", method, path, got.code, got.body)
			}
		}
	}
	if got := ask(http.MethodGet, a.prefix); got.code != http.StatusSeeOther || got.header.Get("Location") != a.prefix+"/" {
		t.Errorf("without the last slash: %d to %q", got.code, got.header.Get("Location"))
	}
	// A path that would be tidied up leads nowhere, and not out of the code.
	for _, path := range []string{"/..", "/../review", "//review", "/./", "//"} {
		if got := ask(http.MethodGet, a.prefix+path); got.code != http.StatusNotFound || got.header.Get("Location") != "" {
			t.Errorf("%s answers %d to %q", path, got.code, got.header.Get("Location"))
		}
	}
	for _, path := range []string{"/assets/", "/assets/nothing"} {
		if got := a.get(path); got.code != http.StatusNotFound {
			t.Errorf("%s answers %d", path, got.code)
		}
	}
	for _, host := range []string{"localhost:" + u.Port(), "evil.example:" + u.Port(), "127.0.0.1"} {
		req := a.request(http.MethodGet, "/", nil)
		req.Host = host
		if got := a.do(a.client, req); got.code != http.StatusForbidden {
			t.Errorf("Host %s with the code answers %d", host, got.code)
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

var addressAttribute = regexp.MustCompile(`\s(href|src|action|data-full|data-status)="([^"]*)"`)

// Every address that the app gives the browser stays under the code.
func TestServeKeepsEveryAddressUnderTheCode(t *testing.T) {
	images := append(manyImages(61), "quay.png", "desk.png", "copy.png")
	b, _ := newSuggest(t, images...)
	b.posts = []string{post(b, "1", "published", images...)}
	b.ok(t, "refresh")
	b.suggest(t, "--model", "ollama/seer")
	a := start(t, b)
	host := strings.TrimSuffix(a.base, a.prefix)

	var queue []string
	seen := map[string]bool{}
	check := func(from, address string) {
		t.Helper()
		switch {
		case strings.HasPrefix(address, "#"):
		case strings.HasPrefix(address, "http://"), strings.HasPrefix(address, "https://"):
			if strings.HasPrefix(address, host+"/") && !strings.Contains(address, "/content/images/") {
				t.Errorf("%s has the full address %s", from, address)
			}
		case !strings.HasPrefix(address, a.prefix+"/"):
			t.Errorf("%s leads out of the code: %q", from, address)
		}
	}
	walk := func(from ...string) {
		queue = from
		clear(seen)
		for len(queue) > 0 {
			path := queue[0]
			queue = queue[1:]
			if seen[path] || len(seen) > 150 {
				continue
			}
			seen[path] = true
			body := a.get(path).body
			if strings.HasPrefix(path, "/assets/") {
				if strings.Contains(body, `fetch("/`) {
					t.Errorf("%s asks outside the code", path)
				}
				continue
			}
			for _, m := range addressAttribute.FindAllStringSubmatch(body, -1) {
				address := html.UnescapeString(m[2])
				check(path, address)
				// The pages behind a form are reached by the posts below.
				if next, ok := strings.CutPrefix(address, a.prefix); ok && strings.HasPrefix(next, "/") && m[1] != "action" {
					next, _, _ = strings.Cut(next, "#")
					queue = append(queue, next)
				}
			}
		}
	}
	walk("/", "/suggest/confirm?model=ollama/seer", "/audits/broken-images")

	image := b.URL + "/content/images/2026/10/quay.png"
	for _, p := range []struct {
		path string
		form url.Values
	}{
		{"/image/decorative", url.Values{"i": {image}, "on": {"0"}}},
		{"/review/1", url.Values{"action": {"reject"}}},
		{"/review/2", url.Values{"action": {"reject"}, "from": {"all"}}},
		{"/refresh", nil},
		{"/audits/broken-images/check", nil},
		{"/audits/duplicates/check", nil},
		{"/suggest/start", url.Values{"model": {"ollama/seer"}}},
		{"/work/stop", url.Values{"id": {"99"}}},
	} {
		req := a.request(http.MethodPost, p.path, p.form)
		req.Header.Set("Sec-Fetch-Site", "same-origin")
		got := a.do(stay, req)
		if got.code != http.StatusSeeOther {
			t.Errorf("%s answers %d\n%s", p.path, got.code, got.body)
		}
		check(p.path, got.header.Get("Location"))
		a.finished()
	}
	walk("/", "/refresh", "/suggest/run", "/audits", "/audits/broken-images", "/audits/duplicates", "/review", "/review/all", "/nothing")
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

	body := a.page("/", "Altsheet dev", `href="https://github.com/kevin-burns/altsheet"`, "68 images, 1 post", "Last refreshed", "Needs attention (2)", `loading="lazy"`, `referrerpolicy="no-referrer"`,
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
	a.page("/?filter=unused", "No post, page, tag, author, newsletter or site setting uses these", "theme", "code injection")

	// With a key that does not see everything, nothing is called unused.
	b.key = contentKey
	b.ok(t, "refresh")
	if body := a.page("/?filter=unused", "cannot tell which images are unused"); strings.Contains(body, "<img ") {
		t.Errorf("unused images are listed:\n%s", body)
	}
}

func TestServeKeepsTheColours(t *testing.T) {
	b, _ := newSuggest(t, "a.png")
	a := start(t, b)
	contains(t, a.get("/?q=a").body, `<html lang="en" data-look="auto">`, `value="auto" aria-pressed="true"`, `name="to" value="/?q=a"`)
	got := a.post("/look", url.Values{"look": {"dark"}, "to": {"/?q=a"}})
	contains(t, got.body, `data-look="dark"`, `value="dark" aria-pressed="true"`, `value="auto" aria-pressed="false"`)
	if got.path != "/?q=a" {
		t.Errorf("after choosing, at %s", got.path)
	}
	contains(t, start(t, b).get("/audits").body, `data-look="dark"`) // the next launch keeps it
	contains(t, a.post("/look", url.Values{"look": {`"><script>`}}).body, `data-look="auto"`)
	for _, to := range []string{"//evil.example/", "https://evil.example/", "/../audits", "evil", "%"} {
		if got := a.post("/look", url.Values{"look": {"light"}, "to": {to}}); got.code != http.StatusOK || got.path != "/" {
			t.Errorf("to %q leads to %d %s", to, got.code, got.path)
		}
	}
}

func TestServeImage(t *testing.T) {
	b, _ := newSuggest(t, "quay.png", "desk.png=A desk by a window")
	b.suggest(t, "--model", "ollama/seer")
	a := start(t, b)
	address := b.URL + "/content/images/2026/10/quay.png"
	path := "/image?i=" + url.QueryEscape(address)
	body := a.page(path, address, "Copy address", "Post 1", "in the text", "no alt text", `href="`+b.URL+`/1/"`, "Boats tied up", "Mark as decorative")
	if strings.Contains(body, "(No alt)") {
		t.Errorf("a missing text is said twice:\n%s", body)
	}
	a.page("/?q=quay&filter=attention", `href="`+a.prefix+`/image?filter=attention&amp;i=`)
	a.page(path+"&q=quay&filter=attention&page=2", `href="`+a.prefix+`/?filter=attention&amp;page=2&amp;q=quay"`, `name="q" value="quay"`)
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

// One image twice in a post: each use is marked for its own text.
func TestServeMarksEachUse(t *testing.T) {
	b, _ := newSuggest(t, "a.png=A boat at the quay", "a.png=image")
	a := start(t, b)
	body := a.page("/image?i="+url.QueryEscape(b.URL+"/content/images/2026/10/a.png"), "A boat at the quay", "(Says nothing)")
	if n := strings.Count(body, "(Says nothing)"); n != 1 {
		t.Errorf("%d uses are marked:\n%s", n, body)
	}
}

func TestServeAudits(t *testing.T) {
	b := newBlog(t)
	other := strings.Replace(b.URL, "127.0.0.1", "localhost", 1)
	loads, missing, external := b.URL+"/content/images/barn_o.jpg", b.URL+"/content/images/lost.jpg", other+"/photos/barn_o.jpg"
	b.posts = []string{fmt.Sprintf(`{"id":"1","title":"Harbour","url":"%s/harbour/","status":"published","updated_at":"2026-10-12T08:30:00.000Z","feature_image":"%s","html":"<img src='%s'><img src='%s'>"}`, b.URL, loads, missing, external)}
	b.ok(t, "refresh")
	a := start(t, b)

	a.page("/audits", "3 of 3 places", "0 of 1 post", "1 of 3 images", "Not checked yet", "Check broken images", "Check duplicates")
	a.page("/audits/alt-text", "no alt text", "Harbour", "lost.jpg", "3 of 3 places need attention")
	a.page("/audits/social-cards", "0 of 1 post")
	a.page("/audits/external-images", external, "localhost", "Harbour", `<img src="`+external+`"`, ">barn_o.jpg<")
	a.page("/audits/broken-images", "Not checked yet")

	got := a.post("/audits/broken-images/check", nil)
	if got.code != http.StatusOK || got.path != "/audits/broken-images" {
		t.Fatalf("%d at %s", got.code, got.path)
	}
	a.finished()
	body := a.page("/audits/broken-images", missing, "the server answered 404", "Broken: 1 of 3 images", "Could not be checked: 0", "Checked 20", `data-name="lost.jpg"`, ">lost.jpg<", "autofocus")
	if strings.Contains(body, external) {
		t.Errorf("an image that loads is listed:\n%s", body)
	}
	a.page("/audits", "1 broken", "Check broken images again")

	a.post("/audits/duplicates/check", nil)
	a.finished()
	a.page("/audits/duplicates", "Same file, uploaded more than once", loads, external, "1 group of the same file", `data-name="barn_o.jpg"`)
}

func TestServeReview(t *testing.T) {
	b, _ := newSuggest(t, "a.png", "b.png", "c.png")
	b.suggest(t, "--model", "ollama/seer")
	a := start(t, b)
	const text = "Boats tied up in a small harbour"
	accept := func(extra ...string) url.Values {
		v := url.Values{"action": {"accept"}, "shown": {text}, "text": {text}}
		for i := 0; i+1 < len(extra); i += 2 {
			v.Set(extra[i], extra[i+1])
		}
		return v
	}

	a.page("/review", "<title>Review a.png", "a.png, 3 left to review", "autofocus", "Post 1", "in the text", "ollama/seer", text, "3 open, 0 accepted, 0 rejected",
		`data-limit="191"`, `data-key="a"`, `data-key="r"`, `data-key="s"`, `name="shown" value="`+text+`"`, "data-shortcuts", "<kbd hidden>",
		"changes nothing on your site", `href="`+a.prefix+`/changes"`)
	got := a.post("/review/1", accept())
	contains(t, got.body, "b.png", "2 open, 1 accepted", "Accepted a.png.")
	if got.path != "/review?id=2&done=1" {
		t.Errorf("after accepting, at %s", got.path)
	}

	// The switch for the keys is kept with the index: the address, and so the browser's own
	// storage, is another one at each launch.
	contains(t, a.get("/review").body, `<input type="checkbox" checked>`)
	a.post("/review/shortcuts", url.Values{"on": {"0"}})
	contains(t, start(t, b).get("/review").body, `<input type="checkbox">`)
	a.post("/review/shortcuts", url.Values{"on": {"1"}})
	contains(t, a.get("/review").body, `<input type="checkbox" checked>`)

	long := strings.Repeat("é", 192)
	got = a.post("/review/2", accept("action", "edit", "text", long))
	if got.code != http.StatusUnprocessableEntity {
		t.Errorf("a long text answers %d", got.code)
	}
	contains(t, got.body, long, "192 characters", "b.png")
	contains(t, b.ok(t, "suggestions"), "2 open, 1 accepted")

	a.post("/review/2", accept("action", "edit", "text", "A red boat"))
	got = a.post("/review/3", url.Values{"action": {"reject"}})
	contains(t, got.body, "Rejected c.png.", "Nothing is open to review")
	contains(t, b.ok(t, "suggestions"), "A red boat", "suggested by you", "0 open, 2 accepted, 1 rejected")
	a.page("/review", "Nothing is open to review")
	a.page("/review/all", "A red boat", "accepted", "rejected", `id="s3" tabindex="-1"`, `aria-describedby="t3"`, `id="t3"`)

	all := a.request(http.MethodPost, "/review/3", url.Values{"action": {"accept"}, "from": {"all"}})
	all.Header.Set("Sec-Fetch-Site", "same-origin")
	if to := a.do(stay, all).header.Get("Location"); to != a.prefix+"/review/all#s3" {
		t.Errorf("a decision in the list goes to %s", to)
	}
	contains(t, b.ok(t, "suggestions"), "0 open, 3 accepted")

	// A page that was open while the text changed records nothing, and keeps what was typed.
	for _, typed := range []string{text, "A green boat"} {
		got = a.post("/review/2", accept("text", typed))
		if got.code != http.StatusConflict {
			t.Errorf("a stale page answers %d", got.code)
		}
		kept := typed
		if typed == text {
			kept = "A red boat" // nothing was typed, so the current text is offered
		}
		contains(t, got.body, "changed while this page was open", `name="shown" value="A red boat"`, ">"+kept+"</textarea>")
		contains(t, b.ok(t, "suggestions"), "A red boat", "0 open, 3 accepted")
	}

	a.page("/review?id=2", `href="`+a.prefix+`/review?id=1"`, "A red boat")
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

	a.page("/review", "no suggestions", `href="`+a.prefix+`/suggest"`)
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
	a.page("/review", "The first suggestions are on their way", `href="`+a.prefix+`/suggest/run"`)
	// A page opened in the middle shows where the run is, and so does every other page.
	s.gate <- struct{}{}
	st = a.until("the third question", func(s workStatus) bool { return s.Done == 2 })
	if st.File != "c.png" || st.Added != 1 || st.Failed != 1 || len(st.Failures) != 1 || st.Failures[0].File != "b.svg" {
		t.Errorf("got %+v", st)
	}
	a.page("/suggest/run", "2 of 4", "c.png", "<progress", `value="2"`, `max="4"`, "b.svg", "only JPEG", "Stop", `<noscript><meta http-equiv="refresh" content="30">`, ">Update<", "New suggestions: <span data-added>1</span>. Failed: <span data-failed>1</span>.")
	if body := a.page("/", "Asking for suggestions", "2 of 4", `href="`+a.prefix+`/suggest/run"`); strings.Contains(body, "Refresh index") {
		t.Errorf("a button for more work is offered:\n%s", body)
	}
	for _, path := range []string{"/audits", "/audits/duplicates", "/audits/broken-images", "/refresh", "/suggest/confirm?model=ollama/seer"} {
		if body := a.page(path, "is going on"); strings.Contains(body, ">Check ") || strings.Contains(body, ">Start<") || strings.Contains(body, ">Refresh index<") {
			t.Errorf("%s offers to start more work:\n%s", path, body)
		}
	}
	a.page("/review", "a.png", "Boats tied up")

	// One thing at a time.
	for _, path := range []string{"/suggest/start", "/refresh", "/audits/duplicates/check", "/audits/broken-images/check"} {
		got := a.post(path, url.Values{"model": {"ollama/seer"}})
		if got.code != http.StatusConflict {
			t.Errorf("%s while a run goes on answers %d", path, got.code)
		}
		contains(t, got.body, "Asking for suggestions", "one thing at a time", `href="`+a.prefix+`/suggest/run"`, ">Stop<")
	}

	a.post("/work/stop", url.Values{"id": {hidden(t, a.page("/suggest/run"), "id")}})
	st = a.finished()
	if st.State != "stopped" || st.Added != 1 || st.Failed != 1 {
		t.Errorf("got %+v", st)
	}
	a.page("/suggest/run", "Stopped", "data-added>1</span>.", "b.svg", "only JPEG", "autofocus")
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
	a.page("/suggest/run", "data-added>2</span>.", "1 place in drafts left out")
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
		a.page(path, "not read your site yet", `action="`+a.prefix+`/refresh"`)
	}
	got := a.post("/refresh", nil)
	if got.code != http.StatusOK || got.path != "/refresh" {
		t.Fatalf("%d at %s", got.code, got.path)
	}
	a.finished()
	a.page("/refresh", "1 added, 0 updated, 0 removed, 0 unchanged")
	a.page("/", "2 images, 1 post")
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
	for _, args := range [][]string{{"serve", "--port", "-1"}, {"serve", "--port", "70000"}, {"serve", "x"}, {"serve", "--no-open"}} {
		if code, _, _ := b.run(t, args...); code != 2 {
			t.Errorf("%v: exit %d", args, code)
		}
	}
	contains(t, b.ok(t, "help"), "serve [--port <n>] [--write]")
	// A wrong setting is said at the start, and not on a page.
	var out, errs strings.Builder
	code := run(t.Context(), []string{"serve"}, func(string) string { return "" }, strings.NewReader(""), &out, &errs)
	if code != 1 || out.Len() != 0 || !strings.Contains(errs.String(), "ALTSHEET_URL") {
		t.Errorf("exit %d, stdout %q, stderr %q", code, out.String(), errs.String())
	}
}

// A key is removed in the form that is used, without the line break it may have been set with.
func TestRedactorTrimsKeys(t *testing.T) {
	redact := redactor(" "+adminKey+"\n", mistralKey+"\r\n")
	if got := redact(adminKey + " " + strings.Repeat("ef", 32) + " " + mistralKey); got != "[key] [key] [key]" {
		t.Errorf("got %q", got)
	}
}
