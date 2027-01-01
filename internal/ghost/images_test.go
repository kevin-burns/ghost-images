package ghost

import (
	"slices"
	"strings"
	"testing"

	"github.com/kevin-burns/ghost-images/internal/library"
)

const up = "https://blog.example/content/images/2026/10/"

func content(url, alt, caption string) library.ImageUse {
	return library.ImageUse{URL: url, Alt: alt, Caption: caption, Role: library.RoleContent}
}

func after(u library.ImageUse, text string) library.ImageUse {
	u.Context.After = text
	return u
}

func card(url string) library.ImageUse {
	return library.ImageUse{URL: url, Role: library.RoleCard}
}

func preview(url string) library.ImageUse {
	return library.ImageUse{URL: url, Role: library.RoleLinkPreview}
}

func check(t *testing.T, got []library.ImageUse, err error, want []library.ImageUse) {
	t.Helper()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !slices.Equal(got, want) {
		t.Errorf("got  %+v\nwant %+v", got, want)
	}
}

// The markup below follows Ghost's own renderers (TryGhost/Koenig, kg-default-nodes).
func TestImagesInHTML(t *testing.T) {
	tests := []struct {
		name, html string
		want       []library.ImageUse
	}{
		{"empty", "", nil},
		{"no images", "<p>text</p>", nil},
		{"image card with caption",
			`<figure class="kg-card kg-image-card kg-card-hascaption"><img src="` + up + `a.jpg" class="kg-image" alt="A boat" loading="lazy" srcset="https://blog.example/content/images/size/w600/2026/10/a.jpg 600w"><figcaption><span>Before the <b>ferry</b> &amp; tea</span></figcaption></figure>`,
			[]library.ImageUse{content(up+"a.jpg", "A boat", "Before the ferry & tea")}},
		{"blank alt counts as missing", `<img src="` + up + `a.jpg" alt="  ">`,
			[]library.ImageUse{content(up+"a.jpg", "", "")}},
		{"no alt attribute", `<img src="` + up + `a.jpg">`,
			[]library.ImageUse{content(up+"a.jpg", "", "")}},
		{"gallery images share the caption",
			`<figure class="kg-card kg-gallery-card kg-width-wide"><div class="kg-gallery-container"><div class="kg-gallery-row"><div class="kg-gallery-image"><img src="` + up + `a.jpg" alt=""></div><div class="kg-gallery-image"><img src="` + up + `b.jpg" alt="B"></div></div></div><figcaption>Two views</figcaption></figure>`,
			[]library.ImageUse{content(up+"a.jpg", "", "Two views"), content(up+"b.jpg", "B", "Two views")}},
		{"a caption does not leak to the next image",
			`<figure><img src="` + up + `a.jpg"><figcaption>One</figcaption></figure><img src="` + up + `b.jpg">`,
			[]library.ImageUse{content(up+"a.jpg", "", "One"), content(up+"b.jpg", "", "")}},
		{"resized copy is the original", `<img src="https://blog.example/content/images/size/w600/format/webp/2026/10/a.jpg">`,
			[]library.ImageUse{content(up+"a.jpg", "", "")}},
		{"the same image twice is two uses", `<img src="` + up + `a.jpg"><img src="` + up + `a.jpg" alt="x">`,
			[]library.ImageUse{content(up+"a.jpg", "", ""), content(up+"a.jpg", "x", "")}},
		{"data URIs and empty sources are not images to manage", `<img src="data:image/gif;base64,R0lGOD"><img src=""><img alt="x">`, nil},
		{"lazy-loading noscript fallback", `<noscript><img src="` + up + `a.jpg" alt="A"></noscript>`,
			[]library.ImageUse{content(up+"a.jpg", "A", "")}},
		{"bookmark",
			`<figure class="kg-card kg-bookmark-card"><a class="kg-bookmark-container" href="https://x.example"><div class="kg-bookmark-metadata"><img class="kg-bookmark-icon" src="https://x.example/i.png" alt=""></div><div class="kg-bookmark-thumbnail"><img src="https://x.example/t.png" alt="" onerror="this.style.display='none'"></div></a><figcaption>Link</figcaption></figure>`,
			[]library.ImageUse{preview("https://x.example/i.png"), preview("https://x.example/t.png")}},
		{"call to action: Ghost's fixed alt is not the author's",
			`<div class="kg-card kg-cta-card"><div class="kg-cta-image-container"><img src="` + up + `a.jpg" alt="CTA Image"></div></div>`,
			[]library.ImageUse{card(up + "a.jpg")}},
		{"product", `<div class="kg-card kg-product-card"><img src="` + up + `a.jpg" class="kg-product-card-image" loading="lazy" /></div>`,
			[]library.ImageUse{card(up + "a.jpg")}},
		{"signup", `<div class="kg-card kg-signup-card"><picture><img class="kg-signup-card-image" src="` + up + `a.jpg" alt="" /></picture></div>`,
			[]library.ImageUse{card(up + "a.jpg")}},
		{"audio", `<div class="kg-card kg-audio-card"><img src="` + up + `a.jpg" alt="audio-thumbnail" class="kg-audio-thumbnail"></div>`,
			[]library.ImageUse{card(up + "a.jpg")}},
		{"header, current version", `<div class="kg-card kg-header-card kg-v2"><picture><img class="kg-header-card-image" src="` + up + `a.jpg" alt="" /></picture></div>`,
			[]library.ImageUse{card(up + "a.jpg")}},
		{"header, first version", `<div class="kg-card kg-header-card" data-kg-background-image="` + up + `a.jpg" style="background-image: url(` + up + `a.jpg)"><h2>Hi</h2></div>`,
			[]library.ImageUse{card(up + "a.jpg")}},
		{"video uses its custom thumbnail, and the poster spacer is ignored",
			`<figure class="kg-card kg-video-card" data-kg-thumbnail=` + up + `t.jpg data-kg-custom-thumbnail=` + up + `c.jpg><video src="v.mp4" poster="https://img.spacergif.org/v1/10x10/0a/spacer.png"></video></figure>`,
			[]library.ImageUse{card(up + "c.jpg")}},
		{"video without a custom thumbnail",
			`<figure class="kg-card kg-video-card" data-kg-thumbnail=` + up + `t.jpg data-kg-custom-thumbnail><video src="v.mp4"></video></figure>`,
			[]library.ImageUse{card(up + "t.jpg")}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := imagesInHTML(tt.html)
			check(t, got, err, tt.want)
		})
	}
}

func lexical(nodes string) string {
	return `{"root":{"type":"root","version":1,"children":[` + nodes + `]}}`
}

func TestImagesInLexical(t *testing.T) {
	tests := []struct {
		name, doc string
		want      []library.ImageUse
	}{
		{"no body", "", nil},
		{"text only", lexical(`{"type":"paragraph","children":[{"type":"extended-text","text":"hi"}]}`), nil},
		{"image with an HTML caption", lexical(`{"type":"image","src":"` + up + `a.jpg","alt":"A boat","caption":"<span>Before the <b>ferry</b> &amp; tea</span>"}`),
			[]library.ImageUse{content(up+"a.jpg", "A boat", "Before the ferry & tea")}},
		{"gallery", lexical(`{"type":"gallery","caption":"Two views","images":[{"row":0,"fileName":"a.jpg","src":"` + up + `a.jpg"},{"src":"` + up + `b.jpg","alt":"B"}]}`),
			[]library.ImageUse{content(up+"a.jpg", "", "Two views"), content(up+"b.jpg", "B", "Two views")}},
		{"HTML card", lexical(`{"type":"html","html":"<div><img src='` + up + `a.jpg' alt='A'></div>"}`),
			[]library.ImageUse{content(up+"a.jpg", "A", "")}},
		{"Markdown card, with raw HTML and a code sample", lexical(`{"type":"markdown","markdown":"![A](` + up + `a.jpg)\n\n<img src=\"` + up + `b.jpg\">\n\n` + "`![no](c.jpg)`" + `"}`),
			[]library.ImageUse{after(content(up+"a.jpg", "A", ""), "![no](c.jpg)"), after(content(up+"b.jpg", "", ""), "![no](c.jpg)")}},
		{"nested node", lexical(`{"type":"list","children":[{"type":"listitem","children":[{"type":"image","src":"` + up + `a.jpg"}]}]}`),
			[]library.ImageUse{content(up+"a.jpg", "", "")}},
		{"bookmark", lexical(`{"type":"bookmark","url":"https://x.example","metadata":{"icon":"https://x.example/i.png","thumbnail":"https://x.example/t.png"}}`),
			[]library.ImageUse{preview("https://x.example/i.png"), preview("https://x.example/t.png")}},
		{"cards with a fixed alt", lexical(`{"type":"header","backgroundImageSrc":"` + up + `h.jpg"},{"type":"signup","backgroundImageSrc":"` + up + `s.jpg"},{"type":"product","productImageSrc":"` + up + `p.jpg"},{"type":"call-to-action","imageUrl":"` + up + `c.jpg"},{"type":"audio","src":"x.mp3","thumbnailSrc":"` + up + `t.jpg"}`),
			[]library.ImageUse{card(up + "h.jpg"), card(up + "s.jpg"), card(up + "p.jpg"), card(up + "c.jpg"), card(up + "t.jpg")}},
		{"call to action with a null image", lexical(`{"type":"call-to-action","imageUrl":null}`), nil},
		{"video prefers its custom thumbnail", lexical(`{"type":"video","src":"v.mp4","thumbnailSrc":"` + up + `t.jpg","customThumbnailSrc":"` + up + `c.jpg"}`),
			[]library.ImageUse{card(up + "c.jpg")}},
		{"an embed's thumbnail is not shown on the page", lexical(`{"type":"embed","metadata":{"type":"video","thumbnail_url":"https://x.example/t.jpg"}}`), nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := imagesInLexical(tt.doc)
			check(t, got, err, tt.want)
		})
	}
}

// A post that cannot be read must be reported, never counted as having no images.
func TestUnreadableContentIsAnError(t *testing.T) {
	for _, doc := range []string{`{`, `[]`, `{"other":1}`} {
		if _, err := imagesInLexical(doc); err == nil {
			t.Errorf("imagesInLexical(%q): want an error", doc)
		}
	}
	if _, err := imagesInHTML(strings.Repeat("<div>", 5000)); err == nil {
		t.Error("imagesInHTML: want an error for HTML the parser gives up on")
	}
}

func TestUploadURL(t *testing.T) {
	const ext = "https://cdn.example/size/w600/a.jpg"
	for in, want := range map[string]string{
		up + "a.jpg": up + "a.jpg",
		"https://blog.example/content/images/size/w600/2026/10/a.jpg":              up + "a.jpg",
		"https://blog.example/content/images/size/w600h400/2026/10/a.jpg":          up + "a.jpg",
		"https://blog.example/content/images/size/w30/format/webp/2026/10/a.jpg":   up + "a.jpg",
		"https://blog.example/sub/content/images/size/w1000/2026/10/size/w1/a.jpg": "https://blog.example/sub/content/images/2026/10/size/w1/a.jpg",
		"/content/images/size/w600/2026/10/a.jpg":                                  "/content/images/2026/10/a.jpg",
		ext: ext,
	} {
		if got := UploadURL(in); got != want {
			t.Errorf("UploadURL(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestContextOfAnImage(t *testing.T) {
	const img = `<figure class="kg-card kg-image-card"><img src="` + up + `a.jpg"><figcaption>Caption</figcaption></figure>`
	long := strings.Repeat("ä", 1500)
	for _, tt := range []struct {
		name, html string
		want       library.Context
	}{
		{"alone", img, library.Context{}},
		{"in the middle", `<h2>The harbour</h2><p>First.</p><p>Boats <b>left</b> at\n six.</p>` + img + `<p>Then rain.</p><p>Last.</p>`,
			library.Context{Heading: "The harbour", Before: "Boats left at six.", After: "Then rain."}},
		{"right under a heading", `<p>Of the part above.</p><h3>Nets</h3>` + img + `<p>Old nets.</p>`, library.Context{Heading: "Nets", After: "Old nets."}},
		{"before a heading", `<p>Boats.</p>` + img + `<h2>Of the next part</h2><p>Other.</p>`, library.Context{Before: "Boats."}},
		{"lists and quotes", `<ul><li><p>One</p></li><li>Two</li></ul>` + img + `<blockquote><p>Said</p><p>so.</p></blockquote>`, library.Context{Before: "Two", After: "Said so."}},
		{"between two images", `<p>Before.</p>` + `<img src="` + up + `b.jpg">` + img + `<p>After.</p>`, library.Context{Before: "Before.", After: "After."}},
		{"the text of a card is not the author's words about it", `<p>Before.</p><div class="kg-card kg-signup-card"><h2>Sign up</h2><p>Now</p></div>` + img, library.Context{Before: "Before."}},
		{"empty paragraphs", `<p>Before.</p><p> </p>` + img, library.Context{Before: "Before."}},
		{"long", `<p>` + long + `b</p>` + img + `<p>c` + long + `</p>`, library.Context{Before: strings.Repeat("ä", 999) + "b", After: "c" + strings.Repeat("ä", 999)}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, err := imagesInHTML(strings.ReplaceAll(tt.html, `\n`, "\n"))
			if err != nil || len(got) == 0 {
				t.Fatalf("got %+v, %v", got, err)
			}
			if c := got[len(got)-1].Context; c != tt.want {
				t.Errorf("got  %+v\nwant %+v", c, tt.want)
			}
		})
	}
}
