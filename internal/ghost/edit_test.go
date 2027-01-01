package ghost

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/kevin-burns/ghost-images/internal/change"
	"github.com/kevin-burns/ghost-images/internal/library"
)

var postID = strings.Repeat("1a", 12)

const (
	stamp = "2026-10-12T08:30:00.000Z"
	page1 = "https://blog.example/one/"
)

// ghostPost builds one post object as Ghost sends it. An empty lexical is sent as null.
func ghostPost(feature, featureAlt, lexical string) string {
	m := map[string]any{"id": postID, "title": "One", "url": page1, "status": "draft", "updated_at": stamp, "html": "<p>x</p>",
		"feature_image": feature, "feature_image_alt": featureAlt, "lexical": nil}
	if lexical != "" {
		m["lexical"] = lexical
	}
	b, err := json.Marshal(m)
	if err != nil {
		panic(err)
	}
	return string(b)
}

func doc(nodes ...string) string {
	return `{"root":{"children":[` + strings.Join(nodes, ",") + `],"direction":null,"type":"root","version":1}}`
}

func img(file, alt string) string {
	return `{"type":"image","version":1,"src":"` + up + file + `","width":1.50e3,"alt":"` + alt + `","caption":""}`
}

// site is a stand-in that holds one post and keeps what is PUT.
type site struct {
	post     string
	resource string
	puts     []string
	status   int    // answer to a PUT, if not 200
	reply    string // the post in the answer to a PUT
	url      string
}

func newSite(t *testing.T, resource, post string) *site {
	t.Helper()
	s := &site{post: post, resource: resource}
	s.url = serve(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/ghost/api/admin/"+s.resource+"/"+postID+"/" || r.URL.Query().Get("formats") != "html,lexical" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL)
		}
		if !strings.HasPrefix(r.Header.Get("Authorization"), "Ghost ") {
			t.Error("no token")
		}
		post := s.post
		if r.Method == http.MethodPut {
			if r.Header.Get("Content-Type") != "application/json" {
				t.Errorf("Content-Type %q", r.Header.Get("Content-Type"))
			}
			b, err := io.ReadAll(r.Body)
			if err != nil {
				t.Error(err)
			}
			s.puts = append(s.puts, string(b))
			if s.status != 0 {
				w.WriteHeader(s.status)
				_ = json.NewEncoder(w).Encode(map[string]any{"errors": []any{map[string]string{"message": "no, " + r.Header.Get("Authorization")}}})
				return
			}
			if s.reply != "" {
				post = s.reply
			}
		}
		_, _ = io.WriteString(w, `{"`+s.resource+`": [`+post+`]}`)
	}).URL
	return s
}

func editor(t *testing.T, url string, cards ...bool) *Editor {
	t.Helper()
	k, err := ParseKey(adminKey)
	if err != nil {
		t.Fatal(err)
	}
	e, err := NewEditor(url, k, len(cards) > 0 && cards[0])
	if err != nil {
		t.Fatal(err)
	}
	return e
}

var ref = library.Ref{Kind: library.KindPost, ID: postID}

// write reads the post, writes the edits and returns the fields of the one PUT body.
func write(t *testing.T, s *site, edits ...change.Edit) map[string]any {
	t.Helper()
	e := editor(t, s.url)
	kind := library.KindPost
	if s.resource == "pages" {
		kind = library.KindPage
	}
	p, err := e.Read(t.Context(), library.Ref{Kind: kind, ID: postID})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.Write(t.Context(), p, edits); err != nil {
		t.Fatal(err)
	}
	if len(s.puts) != 1 {
		t.Fatalf("%d requests", len(s.puts))
	}
	var body map[string][]map[string]any
	if err := json.Unmarshal([]byte(s.puts[0]), &body); err != nil {
		t.Fatal(err)
	}
	if len(body) != 1 || len(body[s.resource]) != 1 {
		t.Fatalf("body %s", s.puts[0])
	}
	return body[s.resource][0]
}

func inText(file, old, text string) change.Edit {
	return change.Edit{Image: up + file, Role: library.RoleContent, Old: old, New: text}
}

func feature(old, text string) change.Edit {
	return change.Edit{Image: up + "f.jpg", Role: library.RoleFeature, Old: old, New: text}
}

func TestReadReturnsThePostAndWhatCanBeEdited(t *testing.T) {
	lex := doc(
		`{"type":"image","src":"`+strings.Replace(up, "images/", "images/size/w600/", 1)+`a.jpg","alt":"  A  "}`,
		`{"type":"toggle","children":[{"type":"gallery","images":[{"src":"/content/images/2026/10/b.jpg"},{"src":"`+up+`c.jpg","alt":null}]}]}`,
		`{"type":"html","html":"<img src=\"`+up+`h.jpg\" alt=\"H\">"}`,
		`{"type":"markdown","markdown":"![M](`+up+`m.jpg)"}`,
		`{"type":"product","productImageSrc":"`+up+`p.jpg"}`,
		`{"type":"image","src":"data:image/gif;base64,R0","alt":"d"}`,
	)
	raw := "{ \"lexical\" : " + mustQuote(lex) + `,"id":"` + postID + `","url":"` + page1 + `","updated_at":"` + stamp +
		`","feature_image":"` + up + `f.jpg","feature_image_alt":" F ","html":"<img src=\"` + up + `h.jpg\" alt=\"H\">","new_field":1.0}`
	s := newSite(t, "posts", raw)
	p, err := editor(t, s.url).Read(t.Context(), ref)
	if err != nil {
		t.Fatal(err)
	}
	if string(p.Raw) != raw {
		t.Errorf("Raw %s", p.Raw)
	}
	want := []library.ImageUse{
		{URL: up + "f.jpg", Alt: "F", Role: library.RoleFeature},
		{URL: up + "a.jpg", Alt: "A", Role: library.RoleContent},
		{URL: up + "b.jpg", Role: library.RoleContent},
		{URL: up + "c.jpg", Role: library.RoleContent},
	}
	if !reflect.DeepEqual(p.Editable, want) {
		t.Errorf("Editable %+v", p.Editable)
	}
	var it item
	if err := json.Unmarshal([]byte(raw), &it); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(p.Document, it.document(library.KindPost)) {
		t.Errorf("Document %+v", p.Document)
	}
}

func mustQuote(s string) string {
	b, err := json.Marshal(s)
	if err != nil {
		panic(err)
	}
	return string(b)
}

func TestWriteChangesOnlyTheAltBytes(t *testing.T) {
	// Everything that looks like an alt but is not one to change.
	other := `{"type":"html","html":"<img alt=\"old\" src=\"` + up + `a.jpg\">"},{"type":"paragraph","text":"\"alt\":\"old\" \u0041 <&>","alt":"old","n":1E+2}`
	nested := `{"type":"x","children":[{"type":"y","children":[` + img("a.jpg", "old") + `]}]}`
	lex := `{ "root" : {"children":[` + other + "," + img("a.jpg", "old") + ",\n" + nested + "," + img("a.jpg", `keep`) + "," + img("b.jpg", "old") + `],"type":"root"} }`
	text := "Ünï \"q\" \\ <a&b> \u2028 end"
	s := newSite(t, "posts", ghostPost("", "", lex))
	body := write(t, s, inText("a.jpg", "old", text))

	const enc = `"Ünï \"q\" \\ <a&b> \u2028 end"`
	was := img("a.jpg", "old")
	want := strings.ReplaceAll(lex, was, strings.Replace(was, `"old"`, enc, 1))
	if got := body["lexical"]; got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
	if body["updated_at"] != stamp || len(body) != 2 {
		t.Errorf("fields %v", body)
	}
}

func TestWriteAddsOrReplacesAMissingAlt(t *testing.T) {
	src := `"src":"` + up
	lex := doc(
		`{"type":"image",`+src+`a.jpg"}`,
		`{"type":"image","alt":null,`+src+`b.jpg"}`,
		`{"type":"gallery","images":[{`+src+`c.jpg","row":0},{`+src+`d.jpg","alt":""}]}`,
	)
	s := newSite(t, "pages", ghostPost("", "", lex))
	body := write(t, s, inText("a.jpg", "", "A"), inText("b.jpg", "", "B"), inText("c.jpg", "", "C"), inText("d.jpg", "", "D"))
	want := doc(
		`{"type":"image",`+src+`a.jpg","alt":"A"}`,
		`{"type":"image","alt":"B",`+src+`b.jpg"}`,
		`{"type":"gallery","images":[{`+src+`c.jpg","alt":"C","row":0},{`+src+`d.jpg","alt":"D"}]}`,
	)
	if body["lexical"] != want {
		t.Errorf("got %s", body["lexical"])
	}
}

func TestWriteMatchesResizedAndRelativeAddressesAndOldAlts(t *testing.T) {
	lex := doc(
		`{"type":"image","src":"`+strings.Replace(up, "images/", "images/size/w600/", 1)+`a.jpg","alt":" one "}`,
		`{"type":"image","src":"/content/images/2026/10/a.jpg","alt":"two"}`,
	)
	s := newSite(t, "posts", ghostPost("", "", lex))
	body := write(t, s, inText("a.jpg", "one", "1"), inText("a.jpg", "two", "2"))
	want := strings.Replace(strings.Replace(lex, `" one "`, `"1"`, 1), `"two"`, `"2"`, 1)
	if body["lexical"] != want {
		t.Errorf("got %s", body["lexical"])
	}
}

func TestWriteSendsOnlyTheFieldsThatChange(t *testing.T) {
	lex := doc(img("f.jpg", "old"))
	tests := []struct {
		name  string
		edits []change.Edit
		want  []string
	}{
		{"feature", []change.Edit{feature("old", "F")}, []string{"feature_image_alt", "updated_at"}},
		{"content", []change.Edit{inText("f.jpg", "old", "C")}, []string{"lexical", "updated_at"}},
		{"both", []change.Edit{feature("old", "F"), inText("f.jpg", "old", "C")}, []string{"feature_image_alt", "lexical", "updated_at"}},
	}
	for _, tt := range tests {
		for _, resource := range []string{"posts", "pages"} {
			t.Run(resource+" "+tt.name, func(t *testing.T) {
				body := write(t, newSite(t, resource, ghostPost(up+"f.jpg", "old", lex)), tt.edits...)
				if len(body) != len(tt.want) {
					t.Fatalf("fields %v", body)
				}
				for _, k := range tt.want {
					if _, ok := body[k]; !ok {
						t.Errorf("no %s in %v", k, body)
					}
				}
			})
		}
	}
}

func TestWriteSendsUpdatedAtAsGhostSentItAndReturnsTheAnswer(t *testing.T) {
	const odd = "2026-10-12T10:30:00.1+02:00"
	s := newSite(t, "posts", strings.Replace(ghostPost(up+"f.jpg", "", ""), stamp, odd, 1))
	s.reply = ghostPost(up+"f.jpg", "F", "")
	e := editor(t, s.url)
	p, err := e.Read(t.Context(), ref)
	if err != nil {
		t.Fatal(err)
	}
	after, err := e.Write(t.Context(), p, []change.Edit{feature("", "F")})
	if err != nil {
		t.Fatal(err)
	}
	if string(after.Raw) != s.reply || len(after.Editable) != 1 || after.Editable[0].Alt != "F" {
		t.Errorf("after %+v", after)
	}
	if !strings.Contains(s.puts[0], `"updated_at":"`+odd+`"`) {
		t.Errorf("body %s", s.puts[0])
	}
}

func TestMobiledocPostHasOnlyItsFeatureImage(t *testing.T) {
	s := newSite(t, "posts", ghostPost(up+"f.jpg", "", ""))
	p, err := editor(t, s.url).Read(t.Context(), ref)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Editable) != 1 || p.Editable[0].Role != library.RoleFeature {
		t.Errorf("Editable %+v", p.Editable)
	}
}

func TestAnEditThatMatchesNothingSendsNothing(t *testing.T) {
	lex := doc(img("a.jpg", "old"), `{"type":"html","html":"<img src=\"`+up+`h.jpg\">"}`)
	for name, edits := range map[string][]change.Edit{
		"no edits":        nil,
		"other old alt":   {inText("a.jpg", "edited", "new")},
		"other role":      {feature("old", "new")},
		"html card":       {inText("h.jpg", "", "new")},
		"one of two":      {inText("a.jpg", "old", "new"), inText("b.jpg", "", "new")},
		"two for one use": {inText("a.jpg", "old", "new"), inText("a.jpg", "old", "newer")},
	} {
		t.Run(name, func(t *testing.T) {
			s := newSite(t, "posts", ghostPost("", "", lex))
			e := editor(t, s.url)
			p, err := e.Read(t.Context(), ref)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := e.Write(t.Context(), p, edits); err == nil {
				t.Error("no error")
			}
			if len(s.puts) != 0 {
				t.Errorf("sent %v", s.puts)
			}
		})
	}
}

func TestReadRejectsWhatItCannotUse(t *testing.T) {
	tests := map[string]string{
		"lexical not JSON":  ghostPost("", "", `{"root":`),
		"trailing data":     ghostPost("", "", doc()+`x`),
		"no root":           ghostPost("", "", `{}`),
		"too deep":          ghostPost("", "", `{"root":`+strings.Repeat("[", 20000)+strings.Repeat("]", 20000)+`}`),
		"another document":  strings.Replace(ghostPost("", "", ""), postID, strings.Repeat("2b", 12), 1),
		"no updated_at":     `{"id":"` + postID + `"}`,
		"not a post object": `null`,
		"no document":       ``,
	}
	for name, post := range tests {
		t.Run(name, func(t *testing.T) {
			s := newSite(t, "posts", post)
			if _, err := editor(t, s.url).Read(t.Context(), ref); err == nil {
				t.Error("no error")
			}
		})
	}
}

func TestABadRefIsNeverPutInAPath(t *testing.T) {
	s := serve(t, func(_ http.ResponseWriter, r *http.Request) { t.Errorf("request %s", r.URL) })
	e := editor(t, s.URL)
	for _, r := range []library.Ref{
		{Kind: library.KindPost, ID: ""},
		{Kind: library.KindPost, ID: "../users"},
		{Kind: library.KindPost, ID: strings.Repeat("A", 24)},
		{Kind: "user", ID: postID},
	} {
		if _, err := e.Read(t.Context(), r); err == nil {
			t.Errorf("%v: no error", r)
		}
		p := change.Post{Document: library.Document{ID: r.ID, Kind: r.Kind}, Raw: []byte(ghostPost(up+"f.jpg", "", ""))}
		if _, err := e.Write(t.Context(), p, []change.Edit{feature("", "F")}); err == nil {
			t.Errorf("%v: no error from Write", r)
		}
	}
}

func TestFailedRequests(t *testing.T) {
	for _, tt := range []struct {
		status int
		is     error
		says   string
	}{
		{http.StatusNotFound, change.ErrGone, "404"},
		{http.StatusConflict, change.ErrConflict, "409"},
		{http.StatusUnprocessableEntity, nil, "422"},
		{http.StatusFound, nil, "redirects"},
	} {
		s := newSite(t, "posts", ghostPost(up+"f.jpg", "", ""))
		s.status = tt.status
		e := editor(t, s.url)
		p, err := e.Read(t.Context(), ref)
		if err != nil {
			t.Fatal(err)
		}
		_, err = e.Write(t.Context(), p, []change.Edit{feature("", "F")})
		if err == nil || !strings.Contains(err.Error(), tt.says) || (tt.is != nil && !errors.Is(err, tt.is)) {
			t.Errorf("%d: %v", tt.status, err)
			continue
		}
		// The stand-in repeats the token in its message.
		if strings.Contains(err.Error(), "eyJ") || strings.Contains(err.Error(), adminHex) {
			t.Errorf("%d: secret in %v", tt.status, err)
		}
		if len(s.puts) != 1 {
			t.Errorf("%d: %d requests", tt.status, len(s.puts))
		}
	}
}

func TestReadSaysWhenADocumentIsGone(t *testing.T) {
	s := serve(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNotFound) })
	if _, err := editor(t, s.URL).Read(t.Context(), ref); !errors.Is(err, change.ErrGone) {
		t.Errorf("got %v", err)
	}
}

func TestChangingNeedsAnAdminKeyAndASafeAddress(t *testing.T) {
	content, err := ParseKey(contentKey)
	if err != nil {
		t.Fatal(err)
	}
	admin, err := ParseKey(adminKey)
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		site string
		key  Key
		says string
	}{
		{"https://blog.example", content, "Admin API key or a staff access token"},
		{"https://blog.example", Key{}, "no Ghost API key"},
		{"http://blog.example", admin, "https"},
		{"blog.example", admin, "https://example.com"},
	} {
		_, rerr := NewReader(tt.site, tt.key, true)
		_, werr := NewEditor(tt.site, tt.key, true)
		for _, err := range []error{rerr, werr} {
			if err == nil || !strings.Contains(err.Error(), tt.says) || strings.Contains(err.Error(), contentKey) {
				t.Errorf("%s: %v", tt.site, err)
			}
		}
	}
	r, err := NewReader("https://blog.example", admin, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := any(r).(change.Writer); ok {
		t.Error("a Reader can write")
	}
}

// Each kind of use is written, and then its old text is written back. Only the alt text differs
// in between, and at the end nothing does.
func TestRoundTripOfEachKind(t *testing.T) {
	gallery := `{"type":"gallery","images":[{"src":"` + up + `a.jpg","alt":"old","width":1.0},{"src":"` + up + `b.jpg","alt":"kept"}],"caption":"<b>c</b>"}`
	tag := `<p>\u00e9 &amp;</p><img class="x"  alt="old" src="` + up + `a.jpg">`
	md := "# H\r\n\r\n![old](" + up + `a.jpg "T") and *more* | text`
	for name, tt := range map[string]struct {
		feature, lexical, html string
		edit                   change.Edit
	}{
		"feature":  {up + "f.jpg", doc(img("a.jpg", "kept")), "", feature("old", "A new text")},
		"image":    {"", doc(img("a.jpg", "old"), img("b.jpg", "kept")), "", inText("a.jpg", "old", "A new text")},
		"gallery":  {"", doc(gallery), "", inText("a.jpg", "old", "A new text")},
		"html":     {"", doc(cardNode("html", tag)), tag, inText("a.jpg", "old", "A new text")},
		"markdown": {"", doc(cardNode("markdown", md)), rendered(t, "markdown", md), inText("a.jpg", "old", "A new text")},
	} {
		for resource, kind := range map[string]library.Kind{"posts": library.KindPost, "pages": library.KindPage} {
			t.Run(resource+" "+name, func(t *testing.T) {
				alt, lexical, page := "old", tt.lexical, tt.html
				post := func() string {
					return strings.Replace(ghostPost(tt.feature, alt, lexical), mustQuote("<p>x</p>"), mustQuote(page), 1)
				}
				s := newSite(t, resource, post())
				e := editor(t, s.url, true)
				write := func(edit change.Edit) {
					t.Helper()
					p, err := e.Read(t.Context(), library.Ref{Kind: kind, ID: postID})
					if err != nil {
						t.Fatal(err)
					}
					// The stand-in answers with what it held, which is enough here.
					if _, err := e.Write(t.Context(), p, []change.Edit{edit}); err != nil {
						t.Fatal(err)
					}
					var body map[string][]map[string]any
					if err := json.Unmarshal([]byte(s.puts[len(s.puts)-1]), &body); err != nil {
						t.Fatal(err)
					}
					fields := body[resource][0]
					if v, ok := fields["feature_image_alt"].(string); ok {
						alt = v
					}
					if v, ok := fields["lexical"].(string); ok {
						lexical = v
						page = strings.Replace(page, `alt="`+edit.Old+`"`, `alt="`+edit.New+`"`, 1)
					}
					s.post = post()
				}
				write(tt.edit)
				there := alt
				if tt.edit.Role == library.RoleContent {
					there = lexical
				}
				if want := 1; strings.Count(there, "A new text") != want {
					t.Fatalf("written: %s", there)
				}
				if got := strings.Replace(lexical, "A new text", "old", 1); got != tt.lexical {
					t.Errorf("more than the alt text changed:\n%s\n%s", got, tt.lexical)
				}
				back := tt.edit
				back.Old, back.New = back.New, back.Old
				write(back)
				if alt != "old" || lexical != tt.lexical {
					t.Errorf("not as before: %q\n%s\n%s", alt, lexical, tt.lexical)
				}
			})
		}
	}
}

func TestErrorsThatProveThatNothingWasWritten(t *testing.T) {
	for _, tt := range []struct {
		status  int
		reply   string
		refused bool
	}{
		{http.StatusBadRequest, "", true},
		{http.StatusNotFound, "", true},
		{http.StatusConflict, "", true},
		{http.StatusUnprocessableEntity, "", true},
		{http.StatusInternalServerError, "", false},
		{http.StatusBadGateway, "", false},
		{http.StatusFound, "", false},
		{0, "nonsense", false},
	} {
		s := newSite(t, "posts", ghostPost(up+"f.jpg", "", ""))
		s.status, s.reply = tt.status, tt.reply
		e := editor(t, s.url)
		p, err := e.Read(t.Context(), ref)
		if err != nil {
			t.Fatal(err)
		}
		_, err = e.Write(t.Context(), p, []change.Edit{feature("", "F")})
		if err == nil || errors.Is(err, change.ErrRefused) != tt.refused {
			t.Errorf("%d: refused %v: %v", tt.status, !tt.refused, err)
		}
	}
	// Nothing is sent: the edit matches nothing.
	s := newSite(t, "posts", ghostPost(up+"f.jpg", "", ""))
	e := editor(t, s.url)
	p, err := e.Read(t.Context(), ref)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.Write(t.Context(), p, []change.Edit{feature("other", "F")}); !errors.Is(err, change.ErrRefused) {
		t.Errorf("got %v", err)
	}
	// A connection that fails proves nothing.
	gone := serve(t, func(http.ResponseWriter, *http.Request) {})
	e = editor(t, gone.URL)
	gone.Close()
	if _, err := e.Write(t.Context(), p, []change.Edit{feature("", "F")}); err == nil || errors.Is(err, change.ErrRefused) {
		t.Errorf("got %v", err)
	}
}
