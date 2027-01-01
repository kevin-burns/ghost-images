package ghost

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/kevin-burns/ghost-images/internal/change"
	"github.com/kevin-burns/ghost-images/internal/library"
	"github.com/yuin/goldmark"
	gmhtml "github.com/yuin/goldmark/renderer/html"
	"golang.org/x/net/html"
)

const (
	a = up + "a.jpg"
	b = up + "b.jpg"
)

func cardNode(kind, text string) string {
	return `{"type":"` + kind + `","version":1,"` + kind + `":` + mustQuote(text) + `}`
}

// rendered is what Ghost would put in the html field for a card.
func rendered(t testing.TB, kind, text string) string {
	t.Helper()
	if kind == "html" {
		return text
	}
	var out bytes.Buffer
	if err := goldmark.New(goldmark.WithRendererOptions(gmhtml.WithUnsafe())).Convert([]byte(text), &out); err != nil {
		t.Fatal(err)
	}
	return out.String()
}

// cardPost is a post that holds the nodes, with html as its rendering.
func cardPost(html string, nodes ...string) string {
	return strings.Replace(ghostPost("", "", doc(nodes...)), mustQuote("<p>x</p>"), mustQuote(html), 1)
}

func readCards(t testing.TB, post string, cards bool) (change.Post, stored) {
	t.Helper()
	answer := []byte(`{"posts":[` + post + `]}`)
	p, err := postFrom(answer, "posts", ref, cards)
	if err != nil {
		t.Fatal(err)
	}
	s, err := parseStored(p.Raw, ref)
	if err != nil {
		t.Fatal(err)
	}
	return p, s
}

// rewrite changes the alt text old of image into text and returns the card as it is then sent.
func rewrite(t *testing.T, kind, card, image, old, text string) (string, error) {
	t.Helper()
	post := cardPost(rendered(t, kind, card), cardNode(kind, card))
	fields, err := changes([]byte(post), ref, []change.Edit{{Image: image, Role: library.RoleContent, Old: old, New: text}}, true)
	if err != nil {
		return "", err
	}
	var got struct {
		Root struct {
			Children []node `json:"children"`
		} `json:"root"`
	}
	if err := json.Unmarshal([]byte(fields["lexical"].(string)), &got); err != nil {
		t.Fatal(err)
	}
	n := got.Root.Children[0]
	// Nothing but the one string value changes.
	was, now := doc(cardNode(kind, card)), fields["lexical"].(string)
	head := was[:strings.Index(was, `"`+kind+`":"`)]
	if !strings.HasPrefix(now, head) || !strings.HasSuffix(now, `}],"direction":null,"type":"root","version":1}}`) {
		t.Errorf("lexical %s", now)
	}
	return n.HTML + n.Markdown, nil
}

func TestHTMLCardAltForms(t *testing.T) {
	const text = `New "q" 'r' <b> & [x] \ é`
	const dq = `New &quot;q&quot; 'r' &lt;b&gt; &amp; [x] \ é`
	const sq = `New "q" &#39;r&#39; &lt;b&gt; &amp; [x] \ é`
	// {} stands where the card differs: before and after.
	tests := []struct{ name, card, old, was, now string }{
		{"double quoted", `<img class="x" alt="{}" SRC="` + a + `">`, "old", "old", dq},
		{"single quoted", `<IMG Alt = '{}'  src='` + a + `' />`, "old", "old", sq},
		{"unquoted", `<img alt={} src=` + a + `>`, "old", "old", `"` + dq + `"`},
		{"empty", `<img src="` + a + `" alt="{}"/>`, "", "", dq},
		{"no value", `<img alt{} src="` + a + `">`, "", "", `="` + dq + `"`},
		{"nothing after =", `<img src="` + a + `" alt={}>`, "", "", `"` + dq + `"`},
		{"no alt", `<img{} src="` + a + `"/>`, "", "", ` alt="` + dq + `"`},
		{"entities in the old", `<img src="` + a + `" alt="{}">`, `A & "B"`, `A &amp; &quot;B&quot;`, dq},
		{"the first of two alts counts", `<img src="` + a + `" alt="{}" alt="no">`, "old", "old", dq},
		{"look-alikes are left alone", `<!-- <img src="` + a + `" alt="old"> --><script>'<img src="` + a + `" alt="old">'</script>` +
			`<style><img alt="old"></style><textarea><img src="` + a + `" alt="old"></textarea>` +
			`<template><img src="` + a + `" alt="old"></template><p data-x='<img alt="old">'>alt="old"</p><img src="` + a + `" alt="{}">`, "old", "old", dq},
		{"noscript", `<img data-src="x"><noscript><img src="` + a + `" alt="{}"></noscript>`, "old", "old", dq},
		{"two equal images", "<img src=\"" + a + "\" alt=\"{}\">\r\n<img src=\"" + a + "\" alt=\"{}\">\r\n", "old", "old", dq},
		{"srcset and resized", `<img srcset="` + a + ` 600w" src="` + strings.Replace(a, "images/", "images/size/w600/", 1) + `" alt="{}">`, "old", "old", dq},
		{"relative", `<img src="/content/images/2026/10/a.jpg" alt="{}">`, "old", "old", dq},
		{"malformed", `<div><p><img src="` + a + `" alt="{}" "junk <<b></div></i><img alt="x"`, "old", "old", dq},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			before := strings.ReplaceAll(tt.card, "{}", tt.was)
			got, err := rewrite(t, "html", before, a, tt.old, text)
			if err != nil {
				t.Fatal(err)
			}
			if want := strings.ReplaceAll(tt.card, "{}", tt.now); got != want {
				t.Errorf("got  %q\nwant %q", got, want)
			}
		})
	}
}

func TestMarkdownCardAltForms(t *testing.T) {
	// Written as it is: Ghost's Markdown drops a character that is written as an escape.
	const md = `N "q" (x) & é > 'r' a_b #1`
	const text = md
	tests := []struct{ name, card, old, was, now string }{
		{"inline", `![{}](` + a + `)`, "old", "old", md},
		{"title, in a link", `[![{}](` + a + ` "T ](")](https://x.example)`, "old", "old", md},
		{"empty", `![{}](` + a + `)`, "", "", md},
		{"entities in the old", `![{}](` + a + `)`, `A & "B"`, `A &amp; &quot;B&quot;`, md},
		{"nested brackets", `![{}](` + a + `)`, "a [b] c", "a [b] c", md},
		{"code is not an image", "`![old](" + a + ")`\n\n```\n![old](" + a + ")\n```\n\n    ![old](" + a + ")\n\n![{}](" + a + ")", "old", "old", md},
		{"two equal, Windows lines", "# H\r\n\r\n![{}](" + a + ")\r\ntext ![{}](" + a + ")\r\n", "old", "old", md},
		{"relative, in a quote and a list", "> - ![{}](/content/images/2026/10/a.jpg)", "old", "old", md},
		{"raw inline tag", `x <img src="` + a + `" alt="{}"> y`, "old", "old", `N &quot;q&quot; (x) &amp; é &gt; 'r' a_b #1`},
		{"raw block", "<div>\n<!-- <img src=\"" + a + "\" alt=\"old\"> -->\n<img src='" + a + "' alt='{}'>\n</div>\n", "old", "old", `N "q" (x) &amp; é &gt; &#39;r&#39; a_b #1`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			before := strings.ReplaceAll(tt.card, "{}", tt.was)
			got, err := rewrite(t, "markdown", before, a, tt.old, text)
			if err != nil {
				t.Fatal(err)
			}
			if want := strings.ReplaceAll(tt.card, "{}", tt.now); got != want {
				t.Errorf("got  %q\nwant %q", got, want)
			}
		})
	}
}

func TestWritingTheOldTextBackRestoresTheCard(t *testing.T) {
	for kind, card := range map[string]string{
		"html":     `<img src="` + a + `" alt="A &amp; &quot;B&quot;"><img alt='c' src="` + b + `">`,
		"markdown": `![A (1) + B](` + a + `) <img src="` + b + `" alt="c">`,
	} {
		p, _ := readCards(t, cardPost(rendered(t, kind, card), cardNode(kind, card)), true)
		if len(p.Editable) != 2 {
			t.Fatalf("%s: %+v", kind, p.Editable)
		}
		for _, u := range p.Editable {
			changed, err := rewrite(t, kind, card, u.URL, u.Alt, `other "text" & more`)
			if err != nil {
				t.Fatal(err)
			}
			back, err := rewrite(t, kind, changed, u.URL, `other "text" & more`, u.Alt)
			if err != nil || back != card {
				t.Errorf("%s: %v\ngot  %q\nwant %q", kind, err, back, card)
			}
		}
	}
}

func TestImagesLeftOutOfCards(t *testing.T) {
	tests := []struct{ name, kind, card string }{
		{"reference", "markdown", "![old][r] ![r] ![r][]\n\n[r]: " + a},
		{"reference next to a link", "markdown", "![old][r] [x](" + a + ")\n\n[r]: " + a},
		{"code", "markdown", "`![old](" + a + ")`"},
		{"bookmark", "html", `<figure class="kg-card kg-bookmark-card"><img src="` + a + `" alt="old"></figure>`},
		{"product", "markdown", `<div class="kg-product-card"><img src="` + a + `" alt="old"></div>`},
		{"template", "html", `<template><img src="` + a + `" alt="old"></template>`},
		{"data address", "html", `<img src="data:image/gif;base64,R0" alt="old">`},
		{"tag over quoted lines", "markdown", "> x <img src=\"" + a + "\"\n> alt=\"old\">"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p, _ := readCards(t, cardPost(rendered(t, tt.kind, tt.card), cardNode(tt.kind, tt.card)), true)
			if len(p.Editable) != 0 {
				t.Errorf("Editable %+v", p.Editable)
			}
		})
	}
}

func TestACardImageThatThePageDoesNotShowTheSameWayIsLeftOut(t *testing.T) {
	post := cardPost(`<img src="`+a+`" alt="typeset “old”">`, cardNode("markdown", `![typeset "old"](`+a+`)`))
	if p, _ := readCards(t, post, true); len(p.Editable) != 0 {
		t.Errorf("Editable %+v", p.Editable)
	}
}

func TestOneEditReachesNodesAndCardsOnlyWithPermission(t *testing.T) {
	card := `<img src="` + a + `" alt="old"><img src="` + b + `" alt="old">`
	md := `![old](` + a + `)`
	html := `<img src="` + a + `" alt="old">` + card + rendered(t, "markdown", md)
	post := cardPost(html, img("a.jpg", "old"), cardNode("html", card), cardNode("markdown", md))
	use := library.ImageUse{URL: a, Alt: "old", Role: library.RoleContent}
	other := library.ImageUse{URL: b, Alt: "old", Role: library.RoleContent}
	for _, cards := range []bool{false, true} {
		s := newSite(t, "posts", post)
		e := editor(t, s.url, cards)
		p, err := e.Read(t.Context(), ref)
		if err != nil {
			t.Fatal(err)
		}
		want := []library.ImageUse{use}
		if cards {
			want = []library.ImageUse{use, use, other, use}
		}
		if !slices.Equal(p.Editable, want) {
			t.Errorf("cards %v: Editable %+v", cards, p.Editable)
		}
		if _, err := e.Write(t.Context(), p, []change.Edit{inText("a.jpg", "old", "new")}); err != nil {
			t.Fatal(err)
		}
		wantCard, wantMD := card, md
		if cards {
			wantCard, wantMD = strings.Replace(card, `"old"`, `"new"`, 1), `![new](`+a+`)`
		}
		var body struct {
			Posts []struct {
				Lexical string `json:"lexical"`
			} `json:"posts"`
		}
		if err := json.Unmarshal([]byte(s.puts[0]), &body); err != nil {
			t.Fatal(err)
		}
		if want := doc(img("a.jpg", "new"), cardNode("html", wantCard), cardNode("markdown", wantMD)); body.Posts[0].Lexical != want {
			t.Errorf("cards %v: got  %s\nwant %s", cards, body.Posts[0].Lexical, want)
		}
	}
}

func TestOnlyTheChangedCharactersAreEncodedAnew(t *testing.T) {
	// Escapes that another encoder would write differently.
	const card = `"<p>\u00e9 \ud83d\ude00 \/ \u003c<\/p><img src=\"` + a + `\" alt=\"old\">\u0041"`
	lex := doc(`{"type":"html","html":` + card + `}`)
	var text string
	if err := json.Unmarshal([]byte(card), &text); err != nil {
		t.Fatal(err)
	}
	post := strings.Replace(cardPost(text), mustQuote(doc()), mustQuote(lex), 1)
	fields, err := changes([]byte(post), ref, []change.Edit{inText("a.jpg", "old", "new")}, true)
	if err != nil {
		t.Fatal(err)
	}
	if want := strings.Replace(lex, `alt=\"old`, `alt=\"new`, 1); fields["lexical"] != want {
		t.Errorf("got  %s\nwant %s", fields["lexical"], want)
	}
}

func TestATextTheCardCannotHoldSendsNothing(t *testing.T) {
	for kind, card := range map[string]string{"html": `<img src="` + a + `" alt="old">`, "markdown": `![old](` + a + `)`} {
		if got, err := rewrite(t, kind, card, a, "old", "a\x00b"); err == nil {
			t.Errorf("%s: sent %q", kind, got)
		}
	}
}

// shape is a page without the alt texts of its images.
func shape(t testing.TB, src string) string {
	t.Helper()
	root, err := html.ParseWithOptions(strings.NewReader(src), html.ParseOptionEnableScripting(false))
	if err != nil {
		t.Fatal(err)
	}
	for n := range root.Descendants() {
		if n.Type == html.ElementNode && n.Data == "img" {
			n.Attr = slices.DeleteFunc(n.Attr, func(at html.Attribute) bool { return at.Key == "alt" })
		}
	}
	var out bytes.Buffer
	if err := html.Render(&out, root); err != nil {
		return "unrenderable: " + err.Error()
	}
	return out.String()
}

// fuzzCard writes text as the alt of each editable image in turn. Writing may be refused; if it
// is not, only those alt texts may differ.
func fuzzCard(t *testing.T, kind, card, text string) {
	// A card comes out of JSON, so it is always valid UTF-8.
	card = string([]rune(card))
	var us uses
	if us.walkLexical(node{Type: kind, HTML: card, Markdown: card}) != nil {
		return
	}
	post := cardPost(rendered(t, kind, card), cardNode(kind, card))
	p, s := readCards(t, post, true)
	for _, u := range p.Editable {
		fields, err := changes(p.Raw, ref, []change.Edit{{Image: u.URL, Role: u.Role, Old: u.Alt, New: text}}, true)
		if err != nil {
			continue
		}
		var got struct {
			Root struct {
				Children []node `json:"children"`
			} `json:"root"`
		}
		if err := json.Unmarshal([]byte(fields["lexical"].(string)), &got); err != nil {
			t.Fatal(err)
		}
		changed := got.Root.Children[0].HTML + got.Root.Children[0].Markdown
		var after uses
		if err := after.walkLexical(got.Root.Children[0]); err != nil {
			t.Fatal(err)
		}
		before := slices.Clone(us)
		before.resolve(s.URL)
		after.resolve(s.URL)
		if len(before) != len(after) {
			t.Fatalf("%q -> %q: images %+v %+v", card, changed, before, after)
		}
		for i := range before {
			want := before[i]
			if want.URL == u.URL && want.Role == u.Role && want.Alt == u.Alt && after[i].Alt != want.Alt {
				want.Alt = strings.TrimSpace(text)
			}
			if after[i].URL != want.URL || after[i].Role != want.Role || after[i].Alt != want.Alt || after[i].Caption != want.Caption {
				t.Fatalf("%q -> %q: image %d %+v, want %+v", card, changed, i, after[i], want)
			}
		}
		if shape(t, rendered(t, kind, card)) != shape(t, rendered(t, kind, changed)) {
			t.Fatalf("%q -> %q: more than alt texts changed", card, changed)
		}
	}
}

func FuzzHTMLCard(f *testing.F) {
	for _, s := range []string{`<img src="` + a + `" alt="old">`, `<IMG alt=x src=/a.jpg/>`, `<img alt src=a><img src=a alt= >`,
		`<!--<img src=a>--><noscript><img src=a></noscript>`, `<template><img src=a></template><svg><style><img src=a></style></svg>`,
		`<table><img src=a alt='&amp'></table><a><p><img src=a`, "<div class=kg-product-card>\r\n<img src=a></div><img src=a>"} {
		f.Add(s, `N "q" 'r' <&> \`)
	}
	f.Fuzz(func(t *testing.T, card, text string) { fuzzCard(t, "html", card, text) })
}

func FuzzMarkdownCard(f *testing.F) {
	for _, s := range []string{`![old](a.jpg)`, "![a [b] c](<a.jpg> 't')\r\n`![x](a.jpg)`", "![r][r] ![r](a.jpg)\n\n[r]: a.jpg",
		`![x [y](a.jpg) z](a.jpg)`, "<div>\n<img src=a.jpg alt=q>\n</div>\n\n> x <img src=a.jpg>", `[![](a.jpg)](b) \![n](a.jpg)`} {
		f.Add(s, "N *s* _u_ `c` [x] <&> \\ !\n# h")
	}
	f.Fuzz(func(t *testing.T, card, text string) { fuzzCard(t, "markdown", card, text) })
}

// What Ghost's Markdown would read as formatting, or drop, is not written into a Markdown image.
func TestTextsAMarkdownImageCannotTake(t *testing.T) {
	card := `![old](` + a + `)`
	for _, text := range []string{
		`a \ b`, "a `b`", "*a*", "[a]", "a]", "a ~b~", "a^b^", "a | b", "a <b>", "a\nb", "a\rb", "a ==b==",
		"_a_", "a _b", "a_ b", "_", "snake__case", "a &amp; b", "a &#42; b", "a &#x2A; b", "&copy;",
	} {
		if got, err := rewrite(t, "markdown", card, a, "old", text); err == nil || !strings.Contains(err.Error(), "would be read as formatting by Markdown") {
			t.Errorf("%q: got %q, %v", text, got, err)
		}
	}
	for _, text := range []string{`A "quoted" word (and more)`, "IMG_4032 and max_line_length", "R&D; 5 > 4 & 3 = 3!", "AT&T", "a & b;", "é_é #1 +2"} {
		got, err := rewrite(t, "markdown", card, a, "old", text)
		if want := "![" + text + "](" + a + ")"; err != nil || got != want {
			t.Errorf("%q: got %q, %v", text, got, err)
		}
	}
	// In a tag inside a Markdown card a | would end a cell of a table. An HTML card has no tables.
	tag := `<img src="` + a + `" alt="old">`
	for kind, want := range map[string]string{"markdown": `a &#124; b`, "html": `a | b`} {
		got, err := rewrite(t, kind, tag, a, "old", "a | b")
		if want := strings.Replace(tag, "old", want, 1); err != nil || got != want {
			t.Errorf("%s: got %q, %v", kind, got, err)
		}
	}
}

func TestCheckSaysWhatWriteWouldRefuseAndSendsNothing(t *testing.T) {
	md := `![old](` + a + `)`
	s := newSite(t, "posts", cardPost(img("b.jpg", "old")+rendered(t, "markdown", md), img("b.jpg", "old"), cardNode("markdown", md), img("a.jpg", "old")))
	e := editor(t, s.url, true)
	p, err := e.Read(t.Context(), ref)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.Check(p, inText("b.jpg", "old", "*new*")); err != nil {
		t.Errorf("an image block takes any text: %v", err)
	}
	// The edit covers the Markdown card and a block, so all of it is refused.
	for _, edit := range []change.Edit{inText("a.jpg", "old", "*new*"), inText("a.jpg", "gone", "new")} {
		if err := e.Check(p, edit); err == nil {
			t.Errorf("%+v: no error", edit)
		}
	}
	if len(s.puts) != 0 {
		t.Errorf("sent %v", s.puts)
	}
}

func TestReadSaysWhichUsesAreInCards(t *testing.T) {
	md := `![old](` + a + `)`
	post := cardPost(img("a.jpg", "old")+rendered(t, "markdown", md), img("a.jpg", "old"), cardNode("markdown", md))
	use := library.ImageUse{URL: a, Alt: "old", Role: library.RoleContent}
	for _, cards := range []bool{false, true} {
		p, _ := readCards(t, post, cards)
		want := []library.ImageUse(nil)
		if cards {
			want = []library.ImageUse{use}
		}
		if p.Cards != cards || !slices.Equal(p.InCards, want) {
			t.Errorf("cards %v: %v %+v", cards, p.Cards, p.InCards)
		}
	}
}
