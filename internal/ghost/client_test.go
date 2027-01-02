package ghost

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/kevin-burns/altsheet/internal/library"
)

// Built at run time so that no key-shaped text is in the repository.
var (
	contentKey = strings.Repeat("ab", 13)
	adminID    = strings.Repeat("cd", 12)
	adminHex   = strings.Repeat("ef", 32)
	adminKey   = adminID + ":" + adminHex
)

func connect(t *testing.T, site, key string) *Client {
	t.Helper()
	k, err := ParseKey(key)
	if err != nil {
		t.Fatal(err)
	}
	c, err := Connect(site, k)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func read(t *testing.T, c *Client) ([]library.Document, error) {
	t.Helper()
	stamps, err := c.List(t.Context())
	if err != nil {
		return nil, err
	}
	var refs []library.Ref
	for _, s := range stamps {
		refs = append(refs, s.Ref)
	}
	var docs []library.Document
	for d, err := range c.Documents(t.Context(), refs) {
		if err != nil {
			return docs, err
		}
		if d.Kind == library.KindSite && len(d.Images) == 0 && d.Unread == "" {
			continue // every site has one
		}
		docs = append(docs, d)
	}
	return docs, nil
}

// serve starts a site whose posts and pages h answers for. It has no tags, authors, newsletters
// or settings; see serveAll for a site that does.
func serve(t *testing.T, h http.HandlerFunc) *httptest.Server {
	t.Helper()
	return serveAll(t, func(w http.ResponseWriter, r *http.Request) {
		asked := path.Base(r.URL.Path)
		if asked == "settings" {
			_, _ = io.WriteString(w, `{"settings":[]}`)
			return
		}
		for _, name := range []string{"tags", "users", "authors", "newsletters"} {
			if asked == name {
				answer(w, name, "", "null", 0)
				return
			}
		}
		h(w, r)
	})
}

func serveAll(t *testing.T, h http.HandlerFunc) *httptest.Server {
	t.Helper()
	s := httptest.NewServer(h)
	t.Cleanup(s.Close)
	return s
}

// answer writes one page of a browse response in the shape Ghost 6.85 sends.
func answer(w http.ResponseWriter, resource, items string, next string, total int) {
	w.Header().Set("Content-Type", "application/json")
	_, _ = fmt.Fprintf(w, `{%q:[%s],"meta":{"pagination":{"page":1,"limit":50,"pages":1,"total":%d,"next":%s,"prev":null}}}`, resource, items, total, next)
}

func TestDocumentsReadsPostsThenPagesAcrossPaging(t *testing.T) {
	s := serve(t, func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("order") != "id asc" {
			t.Errorf("order = %q: paging needs a stable order", q.Get("order"))
		}
		switch r.URL.Path + "#" + q.Get("page") {
		case "/blog/ghost/api/admin/posts/#1":
			answer(w, "posts", `{"id":"1","title":"One","url":"https://b.example/one/","status":"published","visibility":"public","updated_at":"2026-10-12T08:30:00.000Z",
				"html":"<h2>Part</h2><p>It begins.</p><img src=\"`+up+`in.jpg\" alt=\"In\">","feature_image":"https://b.example/content/images/size/w600/2026/10/f.jpg","feature_image_alt":"F","feature_image_caption":"<i>By</i> me",
				"og_image":"`+up+`og.jpg","twitter_image":"`+up+`tw.jpg"}`, "2", 2)
		case "/blog/ghost/api/admin/posts/#2":
			answer(w, "posts", `{"id":"2","title":"Two","url":"u2","status":"draft","visibility":"members","updated_at":"2026-10-13T08:30:00.000Z","html":null,"feature_image":null,"og_image":null,"twitter_image":null}`, "null", 2)
		case "/blog/ghost/api/admin/pages/#1":
			answer(w, "pages", `{"id":"3","title":"About","url":"u3","status":"published","visibility":"public","updated_at":"2026-10-14T08:30:00.000Z","html":"<p>x</p>"}`, "null", 1)
		default:
			t.Errorf("unexpected request %s", r.URL)
			w.WriteHeader(http.StatusNotFound)
		}
	})
	got, err := read(t, connect(t, s.URL+"/blog/", adminKey))
	if err != nil {
		t.Fatal(err)
	}
	want := []library.Document{
		{ID: "1", Kind: library.KindPost, Title: "One", URL: "https://b.example/one/", Status: "published", UpdatedAt: time.Date(2026, 10, 12, 8, 30, 0, 0, time.UTC),
			Images: []library.ImageUse{
				{URL: "https://b.example/content/images/2026/10/f.jpg", Alt: "F", Caption: "By me", Role: library.RoleFeature, Context: library.Context{After: "It begins."}},
				{URL: up + "og.jpg", Role: library.RoleOpenGraph},
				{URL: up + "tw.jpg", Role: library.RoleTwitter},
				{URL: up + "in.jpg", Alt: "In", Role: library.RoleContent, Context: library.Context{Heading: "Part", Before: "It begins."}},
			}},
		{ID: "2", Kind: library.KindPost, Title: "Two", URL: "u2", Status: "draft", UpdatedAt: time.Date(2026, 10, 13, 8, 30, 0, 0, time.UTC)},
		{ID: "3", Kind: library.KindPage, Title: "About", URL: "u3", Status: "published", UpdatedAt: time.Date(2026, 10, 14, 8, 30, 0, 0, time.UTC)},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got  %+v\nwant %+v", got, want)
	}
}

func TestDocumentsAsksOnlyForTheGivenIDs(t *testing.T) {
	var asked []string
	s := serve(t, func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.URL.Path+" "+r.URL.Query().Get("filter"))
		answer(w, "posts", "", "null", 0)
	})
	var refs []library.Ref
	for i := range pageSize + 1 {
		refs = append(refs, library.Ref{Kind: library.KindPage, ID: fmt.Sprintf("%d", i)})
	}
	for _, err := range connect(t, s.URL, adminKey).Documents(t.Context(), refs) {
		if err != nil {
			t.Fatal(err)
		}
	}
	if len(asked) != 2 || !strings.HasPrefix(asked[0], "/ghost/api/admin/pages/ id:[0,1,") || asked[1] != fmt.Sprintf("/ghost/api/admin/pages/ id:[%d]", pageSize) {
		t.Errorf("asked %q", asked)
	}
}

func TestRelativeImageAddressesAreMadeAbsolute(t *testing.T) {
	s := serve(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "pages") {
			answer(w, "pages", "", "null", 0)
			return
		}
		answer(w, "posts", `{"id":"1","url":"https://blog.example/one/","updated_at":"2026-10-12T08:30:00.000Z","html":"<img src='/content/images/size/w600/2026/10/a.jpg'><img src='//cdn.example/b.jpg'><img src='`+up+`c.jpg'>"}`, "null", 1)
	})
	docs, err := read(t, connect(t, s.URL, adminKey))
	if err != nil {
		t.Fatal(err)
	}
	check(t, docs[0].Images, nil, []library.ImageUse{content(up+"a.jpg", "", ""), content("https://cdn.example/b.jpg", "", ""), content(up+"c.jpg", "", "")})
}

// Ghost answers a Content API key with access:false and either no html or the html up to the
// paywall, so what is there cannot be taken for the whole post.
func TestWithheldContentIsUnread(t *testing.T) {
	s := serve(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "pages") {
			answer(w, "pages", "", "null", 0)
			return
		}
		answer(w, "posts", `{"id":"1","access":false,"visibility":"paid","updated_at":"2026-10-12T08:30:00.000Z","html":"<img src=\"`+up+`free.jpg\">"},
			{"id":"2","access":true,"visibility":"public","updated_at":"2026-10-12T08:30:00.000Z","html":""}`, "null", 2)
	})
	docs, err := read(t, connect(t, s.URL, contentKey))
	if err != nil {
		t.Fatal(err)
	}
	if docs[0].Unread == "" || len(docs[0].Images) != 1 {
		t.Errorf("withheld post: want its preview image and a reason, got %+v", docs[0])
	}
	if docs[1].Unread != "" {
		t.Errorf("open post marked unread: %q", docs[1].Unread)
	}
}

func TestUnparsableHTMLIsUnreadAndDoesNotStopTheCrawl(t *testing.T) {
	s := serve(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "pages") {
			answer(w, "pages", "", "null", 0)
			return
		}
		answer(w, "posts", `{"id":"1","updated_at":"2026-10-12T08:30:00.000Z","feature_image":"`+up+`f.jpg","html":"`+strings.Repeat("<div>", 5000)+`"},{"id":"2","updated_at":"2026-10-12T08:30:00.000Z"}`, "null", 2)
	})
	docs, err := read(t, connect(t, s.URL, adminKey))
	if err != nil || len(docs) != 2 {
		t.Fatalf("got %d documents, error %v", len(docs), err)
	}
	if docs[0].Unread == "" || len(docs[0].Images) != 1 {
		t.Errorf("want the feature image and a reason, got %+v", docs[0])
	}
}

func TestACountThatDoesNotMatchIsAnError(t *testing.T) {
	s := serve(t, func(w http.ResponseWriter, _ *http.Request) {
		answer(w, "posts", `{"id":"1","updated_at":"2026-10-12T08:30:00.000Z"}`, "null", 2)
	})
	if _, err := read(t, connect(t, s.URL, adminKey)); err == nil {
		t.Error("one post read of two: want an error")
	}
}

// With a Content API key, Ghost counts tags that it does not send.
func TestAContentKeyGetsFewerTagsThanGhostCounts(t *testing.T) {
	const tag = `{"id":"t%s","name":"Coast","updated_at":"2026-10-12T08:30:00.000Z"}`
	site := func(total2 int) *httptest.Server {
		return serveAll(t, func(w http.ResponseWriter, r *http.Request) {
			asked := path.Base(r.URL.Path)
			if asked == "settings" {
				_, _ = io.WriteString(w, `{"settings":[]}`)
				return
			}
			for _, name := range []string{"posts", "pages", "users", "authors", "newsletters"} {
				if asked == name {
					answer(w, name, "", "null", 0)
					return
				}
			}
			if r.URL.Query().Get("page") == "1" {
				answer(w, "tags", fmt.Sprintf(tag, "1"), "2", 4)
				return
			}
			answer(w, "tags", fmt.Sprintf(tag, "2"), "null", total2)
		})
	}
	same, changed := site(4), site(5)
	if got, err := connect(t, same.URL, contentKey).List(t.Context()); err != nil || len(got) != 3 {
		t.Errorf("Content key: got %v, %v; want the site and two tags", got, err)
	}
	if _, err := connect(t, same.URL, adminKey).List(t.Context()); err == nil {
		t.Error("Admin key: want an error, because it is sent everything")
	}
	if _, err := connect(t, changed.URL, contentKey).List(t.Context()); err == nil {
		t.Error("the count changed between two pages: want an error")
	}
}

func TestPagingThatDoesNotAdvanceIsAnError(t *testing.T) {
	s := serve(t, func(w http.ResponseWriter, _ *http.Request) { answer(w, "posts", "", "1", 2) })
	if _, err := read(t, connect(t, s.URL, adminKey)); err == nil {
		t.Error("want an error, not an endless crawl")
	}
}

func TestContentKeyIsAQueryParameter(t *testing.T) {
	s := serve(t, func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/ghost/api/content/") || r.URL.Query().Get("key") != contentKey || r.Header.Get("Authorization") != "" {
			t.Errorf("wrong request: path %s, has auth header %t", r.URL.Path, r.Header.Get("Authorization") != "")
		}
		answer(w, "posts", "", "null", 0)
	})
	if _, err := read(t, connect(t, s.URL, contentKey)); err != nil {
		t.Fatal(err)
	}
}

func TestAdminKeyIsSentAsAShortLivedToken(t *testing.T) {
	s := serve(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.String(), adminHex) || strings.Contains(r.Header.Get("Authorization"), adminHex) {
			t.Error("the secret itself was sent")
		}
		parts := strings.Split(strings.TrimPrefix(r.Header.Get("Authorization"), "Ghost "), ".")
		if len(parts) != 3 {
			t.Fatalf("token has %d parts", len(parts))
		}
		secret, _ := hex.DecodeString(adminHex)
		mac := hmac.New(sha256.New, secret)
		mac.Write([]byte(parts[0] + "." + parts[1]))
		if base64.RawURLEncoding.EncodeToString(mac.Sum(nil)) != parts[2] {
			t.Error("bad signature")
		}
		var head struct{ Alg, Typ, Kid string }
		var claims struct {
			Iat, Exp int64
			Aud      string
		}
		for i, into := range []any{&head, &claims} {
			b, err := base64.RawURLEncoding.DecodeString(parts[i])
			if err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal(b, into); err != nil {
				t.Fatal(err)
			}
		}
		if head.Alg != "HS256" || head.Kid != adminID || claims.Aud != "/admin/" {
			t.Errorf("header %+v claims %+v", head, claims)
		}
		if life := claims.Exp - claims.Iat; life <= 0 || life > 300 {
			t.Errorf("token lives %d seconds; Ghost allows at most 300", life)
		}
		answer(w, "posts", "", "null", 0)
	})
	if _, err := read(t, connect(t, s.URL, adminKey)); err != nil {
		t.Fatal(err)
	}
}

func TestErrorsExplainAndNeverShowTheKey(t *testing.T) {
	elsewhere := serve(t, func(http.ResponseWriter, *http.Request) { t.Error("followed a redirect") })
	closed := httptest.NewServer(http.NotFoundHandler())
	closed.Close()
	tests := []struct {
		name string
		h    http.HandlerFunc
		want string
	}{
		{"rejected key", func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"errors":[{"message":"Unknown Content API Key","type":"UnauthorizedError"}]}`))
		}, "Unknown Content API Key"},
		{"error that is not JSON", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusBadGateway) }, "502"},
		{"login page with status 200", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("<html>Sign in</html>")) }, "not JSON"},
		{"server repeats the key", func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]any{"errors": []any{map[string]string{
				"message": "bad " + r.URL.Query().Get("key") + r.Header.Get("Authorization"),
			}}})
		}, "400"},
		{"redirect", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Location", elsewhere.URL+"/login?key="+r.URL.Query().Get("key"))
			w.WriteHeader(http.StatusFound)
		}, elsewhere.URL},
		{"connection refused", nil, "connect"},
	}
	for _, tt := range tests {
		for name, key := range map[string]string{"content": contentKey, "admin": adminKey} {
			t.Run(tt.name+"/"+name, func(t *testing.T) {
				url := closed.URL
				if tt.h != nil {
					url = serve(t, tt.h).URL
				}
				_, err := read(t, connect(t, url, key))
				if err == nil {
					t.Fatal("want an error")
				}
				for e := err; e != nil; e = errors.Unwrap(e) {
					for _, secret := range []string{contentKey, adminHex, "eyJ"} {
						if strings.Contains(fmt.Sprintf("%v %+v", e, e), secret) {
							t.Errorf("the error shows a credential: %T", e)
						}
					}
				}
				if !strings.Contains(err.Error(), tt.want) {
					t.Errorf("error %q does not contain %q", err, tt.want)
				}
			})
		}
	}
}

func TestParseKey(t *testing.T) {
	for _, bad := range []string{"", "nope", contentKey + "a", adminID + ":" + adminHex[2:], ":" + adminHex} {
		_, err := ParseKey(bad)
		if err == nil {
			t.Errorf("accepted a key of %d characters", len(bad))
		} else if bad != "" && strings.Contains(err.Error(), bad) {
			t.Error("the error repeats the input")
		}
	}
	for _, good := range []string{contentKey, adminKey, " " + adminKey + "\n"} {
		k, err := ParseKey(good)
		if err != nil {
			t.Fatal(err)
		}
		type holder struct{ K Key }
		shown := fmt.Sprintf("%v %+v %#v %s %v %+v %#v", k, k, k, k, &k, holder{k}, holder{k})
		for _, secret := range []string{contentKey, adminHex} {
			if strings.Contains(shown, secret) {
				t.Error("printing a key shows it")
			}
		}
	}
}

func TestOnlyAnAdminKeySeesEverything(t *testing.T) {
	if connect(t, "https://b.example", contentKey).SeesEverything() {
		t.Error("a Content API key does not see drafts or hidden blocks")
	}
	if !connect(t, "https://b.example", adminKey).SeesEverything() {
		t.Error("an Admin API key does")
	}
}

func TestConnectRefusesAMissingKey(t *testing.T) {
	if _, err := Connect("https://b.example", Key{}); err == nil {
		t.Error("want an error")
	}
}

func TestConnectRefusesAddressesThatAreNotASite(t *testing.T) {
	admin, _ := ParseKey(adminKey)
	for _, bad := range []string{"", "b.example", "ftp://b.example", "https://", "https://u:p@b.example", "https://b.example/?key=1", "http://b.example"} {
		if _, err := Connect(bad, admin); err == nil {
			t.Errorf("Connect(%q): want an error", bad)
		}
	}
	for _, good := range []string{"https://b.example", "https://b.example/blog/", "http://localhost:2368", "http://127.0.0.1:2368"} {
		if _, err := Connect(good, admin); err != nil {
			t.Errorf("Connect(%q): %v", good, err)
		}
	}
}

func TestAFeatureImageThatIsNotAnAddress(t *testing.T) {
	for _, src := range []string{" ", "data:image/png;base64,AA"} {
		d := item{FeatureImage: src, OGImage: up + "og.jpg", HTML: "<p>It begins.</p>"}.document(library.KindPost)
		if want := []library.ImageUse{{URL: up + "og.jpg", Role: library.RoleOpenGraph}}; !reflect.DeepEqual(d.Images, want) {
			t.Errorf("%q: got %+v", src, d.Images)
		}
		if d := (item{FeatureImage: src}).document(library.KindPost); len(d.Images) != 0 {
			t.Errorf("%q alone: got %+v", src, d.Images)
		}
	}
}
