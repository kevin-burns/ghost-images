package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

// These tests run the whole program against a stand-in for Ghost's API.

var (
	contentKey = strings.Repeat("ab", 13)
	adminKey   = strings.Repeat("cd", 12) + ":" + strings.Repeat("ef", 32)
)

// The images are on an address nothing listens on, so these tests never leave this computer.
const (
	harbour = "http://127.0.0.1:1/content/images/2026/10/harbour.jpg"
	desk    = "http://127.0.0.1:1/content/images/2026/10/desk.jpg"
	first   = `{"id":"1","title":"North\u001b[31m coast","url":"https://blog.example/north/","status":"published","updated_at":"2026-10-12T08:30:00.000Z","feature_image":"` + harbour + `","html":"<img src='` + desk + `' alt='A desk'>"}`
	second  = `{"id":"2","title":"Draft two","url":"https://blog.example/p/2/","status":"draft","updated_at":"2026-10-12T08:30:00.000Z","html":"<img src='` + harbour + `' alt='Boats'>"}`
)

type blog struct {
	*httptest.Server
	posts []string
	data  string
	key   string
	// picture is sent for every image but an original, if it is set.
	picture []byte
	// ollama is the address of the model server, if there is one.
	ollama string
	// writes counts the requests that could change the site.
	writes atomic.Int32

	pages []string
	// places are the tags, users (or authors) and newsletters, by resource, and settings the
	// fields of the site's settings.
	places   map[string][]string
	settings map[string]string
	// noNewsletters has the key belong to a role that may not read them.
	noNewsletters bool
	// writable lets a test change the site. Without it a single write fails the test.
	writable bool
	// write is the value of ALTSHEET_WRITE, and stdin what is typed.
	write, stdin string
	// saved counts the changes, which each move updated_at.
	saved int
	// quick makes all changes in the same second.
	quick bool
	// failPut is the id of a post that the site cannot save. With lost set it cannot be read
	// afterwards either. noList makes the lists fail once something has been saved.
	failPut      string
	lost, noList bool
	failed       bool
	// broken has the failing write answered with a server error, while the post can still be read.
	broken bool
	// failAll has every request to the API refused, with this text as the reason.
	failAll string
	// race has the post saved by someone else just before a change arrives.
	race bool
	// onPut is called before a change is made, if it is set.
	onPut func(id string)
}

func newBlog(t *testing.T, posts ...string) *blog {
	t.Helper()
	b := &blog{posts: posts, data: t.TempDir(), key: adminKey}
	b.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			b.writes.Add(1)
		}
		if !strings.HasPrefix(r.URL.Path, "/ghost/") { // an image
			if strings.HasSuffix(r.URL.Path, "_o.jpg") {
				w.Header().Set("Content-Type", "image/jpeg")
				content := "a picture"
				switch {
				case strings.Contains(r.URL.Path, "/11/"):
					content = "a later picture"
				case strings.Contains(r.URL.Path, "harbour"):
					content = "a harbour"
				case strings.Contains(r.URL.Path, "barn"):
					content = "a red barn"
				}
				_, _ = io.WriteString(w, content)
			} else if strings.HasSuffix(r.URL.Path, ".svg") {
				_, _ = io.WriteString(w, `<svg xmlns="http://www.w3.org/2000/svg"/>`)
			} else if b.picture != nil {
				_, _ = w.Write(b.picture)
			} else {
				w.WriteHeader(http.StatusNotFound)
			}
			return
		}
		if b.failAll != "" {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = fmt.Fprintf(w, `{"errors":[{"message":%q}]}`, b.failAll)
			return
		}
		resource, items := "posts", b.posts
		asked := path.Base(r.URL.Path)
		if asked == "settings" {
			list := []map[string]string{}
			for k, v := range b.settings {
				list = append(list, map[string]string{"key": k, "value": v})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"settings": list})
			return
		}
		for _, name := range []string{"tags", "users", "authors", "newsletters"} {
			if asked == name && b.noNewsletters && name == "newsletters" {
				refuse(w, http.StatusForbidden)
				return
			}
			if asked == name {
				resource, items = name, b.places[name]
			}
		}
		if strings.Contains(r.URL.Path, "/pages/") {
			resource, items = "pages", b.pages
		}
		if id := singleID(r.URL.Path); id != "" {
			b.serveOne(w, r, resource, items, id)
			return
		}
		if b.noList && b.saved > 0 {
			refuse(w, http.StatusInternalServerError)
			return
		}
		items = filtered(items, r.URL.Query().Get("filter"))
		_, _ = fmt.Fprintf(w, `{%q:[%s],"meta":{"pagination":{"total":%d,"next":null}}}`, resource, strings.Join(items, ","), len(items))
	}))
	t.Cleanup(func() {
		b.Close()
		if n := b.writes.Load(); n != 0 && !b.writable {
			t.Errorf("the site got %d requests that could change it", n)
		}
	})
	return b
}

func (b *blog) run(t *testing.T, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	var out, errs bytes.Buffer
	code = run(t.Context(), args, b.env, strings.NewReader(b.stdin), &out, &errs)
	// No output may hold the secret of a key, or a token made with it.
	for _, secret := range []string{contentKey, adminKey, strings.Repeat("ef", 32), "eyJ"} {
		if strings.Contains(out.String()+errs.String(), secret) {
			t.Errorf("%v printed a secret", args)
		}
	}
	return code, out.String(), errs.String()
}

func (b *blog) env(name string) string {
	return map[string]string{"ALTSHEET_URL": b.URL, "ALTSHEET_KEY": b.key, "XDG_DATA_HOME": b.data, "LOCALAPPDATA": b.data,
		"ALTSHEET_OLLAMA_URL": b.ollama, "ALTSHEET_WRITE": b.write}[name]
}

func (b *blog) ok(t *testing.T, args ...string) string {
	t.Helper()
	code, out, errs := b.run(t, args...)
	if code != 0 || errs != "" {
		t.Fatalf("%v: exit %d, stderr %q", args, code, errs)
	}
	return out
}

func contains(t *testing.T, got string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(got, w) {
			t.Errorf("missing %q in:\n%s", w, got)
		}
	}
}

func TestRefreshThenAsk(t *testing.T) {
	b := newBlog(t, first, second)
	contains(t, b.ok(t, "refresh"), "2 added", "0 removed", "2 posts and pages", "2 images could not be checked")
	contains(t, b.ok(t, "refresh"), "2 unchanged")
	contains(t, b.ok(t, "refresh", "--full"), "2 updated")
	contains(t, b.ok(t, "images"), "2  "+harbour, "1  "+desk, "2 posts and pages")

	for _, arg := range []string{harbour, "harbour.jpg", strings.Replace(harbour, "/images/", "/images/size/w600/", 1)} {
		out := b.ok(t, "where-used", arg)
		contains(t, out, harbour, "coast", "feature image", "no alt text", "Draft two (draft)", "Boats")
		if strings.Contains(out, desk) || strings.Contains(out, "\x1b") {
			t.Errorf("where-used %s shows another image or a raw control character:\n%q", arg, out)
		}
	}
}

func TestOriginalFile(t *testing.T) {
	b := newBlog(t)
	shrunk, full := b.URL+"/content/images/2026/10/big.jpg", b.URL+"/content/images/2026/10/big_o.jpg"
	b.posts = []string{`{"id":"1","title":"Big","status":"published","updated_at":"2026-10-12T08:30:00.000Z","feature_image":"` + shrunk + `"}`}
	contains(t, b.ok(t, "refresh"), "1 of 1 images")
	for _, arg := range []string{"big.jpg", "big_o.jpg", full} {
		contains(t, b.ok(t, "where-used", arg), shrunk, "original: "+full, "Big")
	}
	var images struct {
		Images []struct{ URL, Original string }
	}
	decode(t, b.ok(t, "images", "--json"), &images)
	if len(images.Images) != 1 || images.Images[0].URL != shrunk || images.Images[0].Original != full {
		t.Errorf("got %+v", images)
	}
}

func TestJSON(t *testing.T) {
	b := newBlog(t, first, second)
	var refreshed struct{ Added, Updated, Removed, Unchanged int }
	decode(t, b.ok(t, "refresh", "--json"), &refreshed)
	if refreshed.Added != 2 {
		t.Errorf("got %+v", refreshed)
	}
	var images struct {
		Coverage struct {
			Documents      int
			Unread         int
			SeesEverything bool   `json:"sees_everything"`
			RefreshedAt    string `json:"refreshed_at"`
		}
		Images []struct {
			URL  string
			Uses int
		}
	}
	decode(t, b.ok(t, "images", "--json"), &images)
	if len(images.Images) != 2 || images.Coverage.Documents != 2 || !images.Coverage.SeesEverything || images.Coverage.RefreshedAt == "" {
		t.Errorf("got %+v", images)
	}
	var used struct {
		Uses []struct {
			Image, Role, Alt string
			Document         struct{ ID, Kind, Title, URL, Status string }
		}
	}
	// The flag is accepted after the image too.
	decode(t, b.ok(t, "where-used", "desk.jpg", "--json"), &used)
	if len(used.Uses) != 1 || used.Uses[0].Alt != "A desk" || used.Uses[0].Image != desk || used.Uses[0].Role != "content" || used.Uses[0].Document.ID != "1" {
		t.Errorf("got %+v", used)
	}
	// An empty list is [], so that scripts need no special case.
	contains(t, b.ok(t, "images", "--unused", "--json"), `"images": []`)
}

func decode(t *testing.T, s string, into any) {
	t.Helper()
	if err := json.Unmarshal([]byte(s), into); err != nil {
		t.Fatalf("%v in %s", err, s)
	}
}

func TestAuditAltText(t *testing.T) {
	b := newBlog(t, first, second)
	b.ok(t, "refresh")
	out := b.ok(t, "audit", "alt-text")
	contains(t, out, "coast", "https://blog.example/north/", "feature image", "no alt text", "harbour.jpg", "1 of 3 places", "From 2 posts")
	if strings.Contains(out, "desk.jpg") || strings.Contains(out, "Draft two") {
		t.Errorf("an image with good alt text is reported:\n%s", out)
	}
	var got struct {
		Checked  int
		Findings []struct {
			Problem, Image, Role string
			Document             struct{ ID string }
		}
		Coverage struct{ Documents int }
	}
	decode(t, b.ok(t, "audit", "alt-text", "--json"), &got)
	if got.Checked != 3 || len(got.Findings) != 1 || got.Findings[0].Problem != "missing" || got.Findings[0].Image != harbour || got.Findings[0].Document.ID != "1" || got.Coverage.Documents != 2 {
		t.Errorf("got %+v", got)
	}

	b.posts = []string{second}
	b.ok(t, "refresh")
	contains(t, b.ok(t, "audit", "alt-text"), "No problems found in 1 place")
	contains(t, b.ok(t, "audit", "alt-text", "--json"), `"findings": []`)
	for _, args := range [][]string{{"audit"}, {"audit", "nope"}} {
		if code, _, errs := b.run(t, args...); code != 2 || !strings.Contains(errs, "alt-text") {
			t.Errorf("%v: exit %d, %q", args, code, errs)
		}
	}
}

func TestAuditSocialCards(t *testing.T) {
	const post = `{"id":"%s","title":"%s","url":"https://blog.example/%s/","status":"published","updated_at":"2026-10-12T08:30:00.000Z","feature_image":"%s","og_image":"%s"}`
	b := newBlog(t,
		fmt.Sprintf(post, "1", "Bare", "bare", "", ""),
		fmt.Sprintf(post, "2", "Fine", "fine", harbour, ""),
		fmt.Sprintf(post, "3", "Two faces", "two", harbour, desk))
	b.ok(t, "refresh")
	out := b.ok(t, "audit", "social-cards")
	contains(t, out, "Bare", "site-wide", "Two faces", "Facebook card: desk.jpg", "X card:        harbour.jpg", "2 of 3 posts and pages", "1 use their feature image", "From 3 posts")
	if strings.Contains(out, "Fine") {
		t.Errorf("a good post is reported:\n%s", out)
	}
	var got struct {
		Checked  int
		Both     int `json:"feature_image_for_both"`
		Findings []struct {
			Problem, Facebook, X string
			Document             struct{ ID string }
		}
	}
	decode(t, b.ok(t, "audit", "social-cards", "--json"), &got)
	if got.Checked != 3 || got.Both != 1 || len(got.Findings) != 2 || got.Findings[0].Problem != "no-image" || got.Findings[1].Problem != "cards-differ" || got.Findings[1].X != harbour {
		t.Errorf("got %+v", got)
	}
}

func TestAuditImages(t *testing.T) {
	b := newBlog(t)
	// The same server under another name stands in for another site.
	other := strings.Replace(b.URL, "127.0.0.1", "localhost", 1)
	loads, missing, external := b.URL+"/content/images/ok_o.jpg", b.URL+"/content/images/lost.jpg", other+"/photos/ext_o.jpg"
	b.posts = []string{fmt.Sprintf(`{"id":"1","title":"Harbour","url":"%s/harbour/","status":"published","updated_at":"2026-10-12T08:30:00.000Z","feature_image":"%s","html":"<img src='%s'><img src='%s'>"}`, b.URL, loads, missing, external)}
	b.ok(t, "refresh")
	b.key = "" // neither needs it

	out := b.ok(t, "audit", "broken-images")
	contains(t, out, missing, "404", "Harbour", "1 of 3 images", "From 1 posts")
	if strings.Contains(out, "ok_o.jpg") || strings.Contains(out, "ext_o.jpg") {
		t.Errorf("an image that loads is reported:\n%s", out)
	}
	out = b.ok(t, "audit", "external-images")
	contains(t, out, "localhost", external, "Harbour", "1 of 3 images")
	if strings.Contains(out, "lost.jpg") {
		t.Errorf("an image on the site is reported:\n%s", out)
	}

	type finding struct {
		Image, Detail string
		Uses          []struct{ Document struct{ ID string } }
	}
	var got struct {
		Checked         int
		Broken, Unknown []finding
		External        []finding
	}
	decode(t, b.ok(t, "audit", "broken-images", "--json"), &got)
	if got.Checked != 3 || len(got.Broken) != 1 || got.Broken[0].Image != missing || got.Broken[0].Uses[0].Document.ID != "1" || got.Unknown == nil {
		t.Errorf("got %+v", got)
	}
	decode(t, b.ok(t, "audit", "external-images", "--json"), &got)
	if len(got.External) != 1 || got.External[0].Image != external || got.External[0].Detail != "localhost" {
		t.Errorf("got %+v", got)
	}
}

func TestSearch(t *testing.T) {
	b := newBlog(t, first)
	b.ok(t, "refresh")
	b.key = ""
	dir := b.URL + "/content/images/2026/10/"
	b.posts = []string{fmt.Sprintf(`{"id":"1","title":"Coast","url":"%s/coast/","status":"published","updated_at":"2026-10-13T08:30:00.000Z","html":"<img src='%sboats.jpg' alt='Nets on the quay'><img src='%sbarn.jpg'>"}`, b.URL, dir, dir)}
	b.key = adminKey
	b.ok(t, "refresh")

	out := b.ok(t, "search", "quay", "boat") // one word from the alt text and one from the name
	contains(t, out, dir+"boats.jpg", "Coast", "alt: Nets on the quay", "1 image ")
	if strings.Contains(out, "barn.jpg") {
		t.Errorf("found an image without the words:\n%s", out)
	}
	contains(t, b.ok(t, "search", "lighthouse"), "0 images")

	var got struct {
		Images []struct {
			Image, Original string
			Uses            []struct{ Alt string }
		}
	}
	decode(t, b.ok(t, "search", "quay", "--json"), &got)
	if len(got.Images) != 1 || got.Images[0].Image != dir+"boats.jpg" || got.Images[0].Original != dir+"boats_o.jpg" || len(got.Images[0].Uses) != 1 || got.Images[0].Uses[0].Alt != "Nets on the quay" {
		t.Errorf("got %+v", got)
	}
	decode(t, b.ok(t, "search", "lighthouse", "--json"), &got)
	if got.Images == nil || len(got.Images) != 0 {
		t.Errorf("got %+v, want an empty list", got)
	}
}

func TestAuditDuplicates(t *testing.T) {
	b := newBlog(t)
	// In the stand-in both harbours are the same file, and the two boats are not.
	dir := b.URL + "/content/images/2026/"
	b.posts = []string{fmt.Sprintf(`{"id":"1","title":"Coast","url":"%[1]s/coast/","status":"published","updated_at":"2026-10-13T08:30:00.000Z",
		"html":"<img src='%[2]s10/harbour.jpg'><img src='%[2]s10/harbour-1.jpg'><img src='%[2]s10/boats.jpg'><img src='%[2]s11/boats.jpg'><img src='%[2]s10/barn.jpg'>"}`, b.URL, dir)}
	b.ok(t, "refresh")
	b.key = ""
	out := b.ok(t, "audit", "duplicates")
	contains(t, out, "Same file", "harbour.jpg", "harbour-1.jpg", "Same name", "10/boats.jpg", "11/boats.jpg", "5 images")
	if strings.Contains(out, "barn.jpg") {
		t.Errorf("an image without a twin is reported:\n%s", out)
	}
	type image struct {
		URL  string
		Uses int
	}
	var got struct {
		Checked  int
		SameFile [][]image `json:"same_file"`
		SameName [][]image `json:"same_name"`
		Unknown  []struct{ Image string }
	}
	decode(t, b.ok(t, "audit", "duplicates", "--json"), &got)
	if got.Checked != 5 || len(got.SameFile) != 1 || len(got.SameFile[0]) != 2 || got.SameFile[0][0].Uses != 1 || len(got.SameName) != 1 || got.Unknown == nil || len(got.Unknown) != 0 {
		t.Errorf("got %+v", got)
	}
}

func TestDecorative(t *testing.T) {
	b := newBlog(t, first)
	b.ok(t, "refresh")
	b.key = ""
	contains(t, b.ok(t, "decorative"), "No image is marked")
	contains(t, b.ok(t, "decorative", "harbour.jpg"), harbour, "marked as decorative")
	contains(t, b.ok(t, "decorative"), harbour)
	contains(t, b.ok(t, "where-used", "harbour.jpg"), "decorative")

	b.key = adminKey
	b.ok(t, "refresh", "--full")
	contains(t, b.ok(t, "audit", "alt-text"), "No problems found", "1 place left out")
	var got struct {
		Decorative int
		Findings   []struct{}
		Images     []struct {
			URL        string
			Decorative bool
		}
	}
	decode(t, b.ok(t, "audit", "alt-text", "--json"), &got)
	if got.Decorative != 1 || len(got.Findings) != 0 {
		t.Errorf("got %+v", got)
	}
	decode(t, b.ok(t, "decorative", "--json"), &got)
	if len(got.Images) != 1 || got.Images[0].URL != harbour || !got.Images[0].Decorative {
		t.Errorf("got %+v", got)
	}

	contains(t, b.ok(t, "decorative", "--undo", "harbour.jpg"), harbour, "no longer")
	contains(t, b.ok(t, "audit", "alt-text"), "no alt text")
	contains(t, b.ok(t, "decorative", "--json"), `"images": []`)
}

// A name that fits two images must not mark either, and nothing is marked if one name is wrong.
func TestDecorativeMarksOnlyWhatIsMeant(t *testing.T) {
	b := newBlog(t)
	dir := b.URL + "/content/images/2026/"
	b.posts = []string{fmt.Sprintf(`{"id":"1","title":"T","url":"%[1]s/t/","status":"published","updated_at":"2026-10-13T08:30:00.000Z",
		"html":"<img src='%[2]s10/a.jpg'><img src='%[2]s11/a.jpg'><img src='%[2]s11/b.jpg'>"}`, b.URL, dir)}
	b.ok(t, "refresh")
	for _, tt := range []struct{ args, want []string }{
		{[]string{"a.jpg"}, []string{"10/a.jpg", "11/a.jpg", "address"}},
		{[]string{"b.jpg", "nope.jpg"}, []string{"nope.jpg"}},
	} {
		code, _, errs := b.run(t, append([]string{"decorative"}, tt.args...)...)
		if code != 1 {
			t.Errorf("%v: exit %d", tt.args, code)
		}
		contains(t, errs, tt.want...)
	}
	contains(t, b.ok(t, "decorative"), "No image is marked")
	b.ok(t, "decorative", dir+"11/a.jpg", "b.jpg")
	out := b.ok(t, "decorative")
	contains(t, out, "11/a.jpg", "11/b.jpg")
	if strings.Contains(out, "10/a.jpg") {
		t.Errorf("marked the wrong image:\n%s", out)
	}
}

func TestUnused(t *testing.T) {
	b := newBlog(t, first, second)
	b.ok(t, "refresh")
	contains(t, b.ok(t, "images", "--unused"), "No known image is unused")
	b.posts = []string{second}
	b.ok(t, "refresh")
	out := b.ok(t, "images", "--unused")
	contains(t, out, desk, "tag", "author")
	if strings.Contains(out, harbour) {
		t.Errorf("a used image is listed:\n%s", out)
	}
}

func TestUnusedIsRefusedWithoutACompleteRead(t *testing.T) {
	b := newBlog(t, first)
	b.key = contentKey
	b.ok(t, "refresh")
	contains(t, b.ok(t, "images"), "Content API key")
	code, out, errs := b.run(t, "images", "--unused")
	if code != 1 || out != "" {
		t.Errorf("exit %d, stdout %q", code, out)
	}
	contains(t, errs, "Admin API key")

	b = newBlog(t, `{"id":"1","title":"Broken","updated_at":"2026-10-12T08:30:00.000Z","html":"`+strings.Repeat("<div>", 5000)+`"}`)
	b.ok(t, "refresh")
	contains(t, b.ok(t, "images"), "1 could not be read completely")
	if code, _, errs := b.run(t, "images", "--unused"); code != 1 || !strings.Contains(errs, "could not be read completely") {
		t.Errorf("exit %d, %q", code, errs)
	}
}

func TestMistakes(t *testing.T) {
	b := newBlog(t, first)
	for _, tt := range []struct {
		args []string
		code int
		want string
	}{
		{nil, 2, "Usage"},
		{[]string{"nope"}, 2, `unknown command "nope"`},
		{[]string{"images", "--nope"}, 2, "nope"},
		{[]string{"images", "extra"}, 2, "extra"},
		{[]string{"where-used"}, 2, "image"},
		{[]string{"search"}, 2, "word"},
		{[]string{"decorative", "--undo"}, 2, "image"},
		{[]string{"search", "--json", "..."}, 2, "word"},
		{[]string{"images"}, 1, "altsheet refresh"},
	} {
		code, out, errs := b.run(t, tt.args...)
		if code != tt.code || out != "" || !strings.Contains(errs, tt.want) {
			t.Errorf("%v: exit %d, stdout %q, stderr %q", tt.args, code, out, errs)
		}
	}
	// Asking a question must not leave an empty index behind.
	if files, _ := filepath.Glob(filepath.Join(b.data, "*", "*")); len(files) != 0 {
		t.Errorf("files were created: %v", files)
	}

	b.ok(t, "refresh")
	if code, _, errs := b.run(t, "where-used", "other.jpg"); code != 1 || !strings.Contains(errs, "other.jpg") {
		t.Errorf("unknown image: exit %d, %q", code, errs)
	}
	b.key = ""
	b.ok(t, "images") // needs no key
	if code, _, errs := b.run(t, "refresh"); code != 1 || !strings.Contains(errs, "ALTSHEET_KEY") {
		t.Errorf("no key: exit %d, %q", code, errs)
	}
	var errs bytes.Buffer
	if code := run(t.Context(), []string{"images"}, func(string) string { return "" }, nil, &errs, &errs); code != 1 || !strings.Contains(errs.String(), "ALTSHEET_URL") {
		t.Errorf("no address: exit %d, %q", code, errs.String())
	}
}

func TestEachSiteHasItsOwnIndex(t *testing.T) {
	a, b := newBlog(t, first), newBlog(t, second)
	b.data = a.data
	a.ok(t, "refresh")
	b.ok(t, "refresh")
	if out := b.ok(t, "images"); strings.Contains(out, desk) {
		t.Errorf("the other site's image is listed:\n%s", out)
	}
	files, err := os.ReadDir(filepath.Join(a.data, "altsheet"))
	if err != nil || len(files) != 2 {
		t.Errorf("got %v, %v", files, err)
	}
}

// An image that only a tag, an author, a newsletter or the site uses is in use.
func TestImagesOutsidePostsAreNotUnused(t *testing.T) {
	const dir = "https://blog.example/content/images/2026/10/"
	b := newBlog(t, first)
	b.places = map[string][]string{
		"tags":        {`{"id":"t1","name":"Coast","url":"https://blog.example/tag/coast/","updated_at":"2026-10-12T08:30:00.000Z","feature_image":"` + dir + `tag.jpg"}`},
		"users":       {`{"id":"u1","name":"Ada","url":"https://blog.example/author/ada/","updated_at":"2026-10-12T08:30:00.000Z","profile_image":"` + dir + `ada.jpg"}`},
		"newsletters": {`{"id":"n1","name":"Weekly","updated_at":null,"header_image":"` + dir + `head.jpg"}`},
	}
	b.settings = map[string]string{"title": "The blog", "logo": dir + "logo.png"}
	contains(t, b.ok(t, "refresh"), "1 added", "From 1 posts and pages")
	contains(t, b.ok(t, "refresh"), "0 added, 0 updated, 0 removed, 1 unchanged posts and pages")
	contains(t, b.ok(t, "images", "--unused"), "No known image is unused")
	contains(t, b.ok(t, "where-used", "tag.jpg"), "Coast (tag)", "tag image")
	contains(t, b.ok(t, "where-used", "ada.jpg"), "Ada (author)", "author photo")
	contains(t, b.ok(t, "where-used", "head.jpg"), "Weekly (newsletter)", "newsletter header")
	contains(t, b.ok(t, "where-used", "logo.png"), "The blog (site)", "site logo")
	contains(t, b.ok(t, "where-used", "--json", "logo.png"), `"kind": "site"`, `"role": "logo"`)
	if out := b.ok(t, "audit", "alt-text"); strings.Contains(out, "tag.jpg") || strings.Contains(out, "logo.png") {
		t.Errorf("an image that cannot have alt text is reported:\n%s", out)
	}

	// Settings have no time of change, and still a new logo is seen.
	b.settings["logo"] = dir + "new.png"
	b.ok(t, "refresh")
	contains(t, b.ok(t, "images", "--unused"), "0  "+dir+"logo.png", "1 images", "theme", "code injection")
}

func TestWhatTheKeyMayNotReadIsNamed(t *testing.T) {
	b := newBlog(t, first)
	b.noNewsletters = true
	contains(t, b.ok(t, "refresh"), "From 1 posts", "does not allow it: newsletters")
	if code, _, errs := b.run(t, "images", "--unused"); code == 0 || !strings.Contains(errs, "newsletters") {
		t.Errorf("exit %d, %q", code, errs)
	}
	contains(t, start(t, b).page("/?filter=unused", "cannot tell which images are unused"), "does not allow it: newsletters")
}

func TestHelpAndVersion(t *testing.T) {
	b := newBlog(t)
	for _, arg := range []string{"help", "--help", "-h"} {
		contains(t, b.ok(t, arg), "Usage", "refresh", "images", "where-used", "ALTSHEET_URL", "ALTSHEET_KEY")
	}
	contains(t, b.ok(t, "images", "--help"), "--unused")
	contains(t, b.ok(t, "version"), "dev", "source: https://github.com/kevin-burns/altsheet")
}
