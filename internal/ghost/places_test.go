package ghost

import (
	"io"
	"net/http"
	"path"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/kevin-burns/ghost-images/internal/library"
)

const (
	tagJSON = `{"id":"t1","name":"Coast","url":"https://blog.example/tag/coast/","updated_at":"2026-10-12T08:30:00.000Z",
		"feature_image":"https://blog.example/content/images/size/w600/2026/10/tag.jpg","og_image":"https://blog.example/content/images/2026/10/og.jpg","twitter_image":null}`
	userJSON = `{"id":"u1","name":"Ada","url":"https://blog.example/author/ada/","status":"active","email":"ada@b.example","updated_at":"2026-10-12T08:30:00.000Z",
		"profile_image":"https://blog.example/content/images/2026/10/ada.jpg","cover_image":"https://blog.example/content/images/2026/10/cover.jpg"}`
	newsletterJSON = `{"id":"n1","name":"Weekly","status":"active","updated_at":null,"header_image":"https://blog.example/content/images/2026/10/head.jpg"}`
	adminSettings  = `{"settings":[{"key":"title","value":"The blog"},{"key":"logo","value":"/content/images/2026/10/logo.png"},{"key":"icon","value":""},
		{"key":"cover_image","value":"https://static.ghost.org/cover.jpg"},{"key":"og_image","value":null},{"key":"twitter_image","value":"https://blog.example/content/images/2026/10/x.jpg"},
		{"key":"portal_button_icon","value":"icon-3"},{"key":"labs","value":{"a":true}},{"key":"members_enabled","value":true}]}`
	contentSettings = `{"settings":{"title":"The blog","logo":"https://blog.example/content/images/2026/10/logo.png","icon":null,"navigation":[{"label":"Home"}]},"meta":{}}`
)

// places answers for a site without posts or pages. A resource in refused gets the answer of a
// key whose role may not read it.
func places(settings string, refused ...string) http.HandlerFunc {
	items := map[string]string{"posts": "", "pages": "", "tags": tagJSON, "users": userJSON, "authors": userJSON, "newsletters": newsletterJSON}
	return func(w http.ResponseWriter, r *http.Request) {
		asked := path.Base(r.URL.Path)
		for _, no := range refused {
			if no == asked {
				w.WriteHeader(http.StatusForbidden)
				_, _ = io.WriteString(w, `{"errors":[{"message":"You do not have permission"}]}`)
				return
			}
		}
		if asked == "settings" {
			_, _ = io.WriteString(w, settings)
			return
		}
		for name, item := range items {
			if asked == name {
				answer(w, name, item, "null", min(1, len(item)))
			}
		}
	}
}

func TestDocumentsReadsTagsAuthorsNewslettersAndTheSite(t *testing.T) {
	at := time.Date(2026, 10, 12, 8, 30, 0, 0, time.UTC)
	s := serveAll(t, places(adminSettings))
	got, err := read(t, connect(t, s.URL, adminKey))
	if err != nil {
		t.Fatal(err)
	}
	want := []library.Document{
		{ID: "t1", Kind: library.KindTag, Title: "Coast", URL: "https://blog.example/tag/coast/", UpdatedAt: at, Images: []library.ImageUse{
			{URL: up + "tag.jpg", Role: library.RoleTag}, {URL: up + "og.jpg", Role: library.RoleOpenGraph}}},
		{ID: "u1", Kind: library.KindAuthor, Title: "Ada", URL: "https://blog.example/author/ada/", UpdatedAt: at, Images: []library.ImageUse{
			{URL: up + "ada.jpg", Role: library.RoleProfile}, {URL: up + "cover.jpg", Role: library.RoleCover}}},
		{ID: "n1", Kind: library.KindNewsletter, Title: "Weekly", Images: []library.ImageUse{{URL: up + "head.jpg", Role: library.RoleHeader}}},
		{ID: "site", Kind: library.KindSite, Title: "The blog", URL: s.URL + "/", Images: []library.ImageUse{
			{URL: s.URL + "/content/images/2026/10/logo.png", Role: library.RoleLogo}, {URL: "https://static.ghost.org/cover.jpg", Role: library.RoleCover},
			{URL: up + "x.jpg", Role: library.RoleTwitter}}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got  %+v\nwant %+v", got, want)
	}
}

func TestPlacesWithAContentKey(t *testing.T) {
	got, err := read(t, connect(t, serveAll(t, places(contentSettings)).URL, contentKey))
	if err != nil {
		t.Fatal(err)
	}
	var kinds []library.Kind
	for _, d := range got {
		kinds = append(kinds, d.Kind)
	}
	if want := []library.Kind{library.KindTag, library.KindAuthor, library.KindNewsletter, library.KindSite}; !reflect.DeepEqual(kinds, want) {
		t.Fatalf("got %v", kinds)
	}
	if site := got[3]; site.Title != "The blog" || len(site.Images) != 1 || site.Images[0].URL != up+"logo.png" {
		t.Errorf("got %+v", site)
	}
}

// Some staff roles may not read everything. What is missing must show, and the rest is still read.
func TestWhatAKeyMayNotReadIsUnread(t *testing.T) {
	got, err := read(t, connect(t, serveAll(t, places(adminSettings, "newsletters", "settings")).URL, adminKey))
	if err != nil {
		t.Fatal(err)
	}
	unread := map[library.Kind]string{}
	for _, d := range got {
		unread[d.Kind] = d.Unread
	}
	if len(got) != 4 || unread[library.KindTag] != "" || unread[library.KindAuthor] != "" {
		t.Errorf("got %+v", got)
	}
	for _, k := range []library.Kind{library.KindNewsletter, library.KindSite} {
		if !strings.Contains(unread[k], "may not read") {
			t.Errorf("%s: %q", k, unread[k])
		}
	}
	if _, err := read(t, connect(t, serveAll(t, places(adminSettings, "posts")).URL, adminKey)); err == nil {
		t.Error("a key that may not read posts must be an error")
	}
}

func TestAddressesOfPlacesAreMadeAbsolute(t *testing.T) {
	d := item{ProfileImage: "//www.gravatar.com/avatar/x?s=250", FeatureImage: "/content/images/2026/10/tag.jpg"}.place(library.KindTag, "https://blog.example")
	if len(d.Images) != 2 || d.Images[0].URL != up+"tag.jpg" || d.Images[1].URL != "https://www.gravatar.com/avatar/x?s=250" {
		t.Errorf("got %+v", d.Images)
	}
}

func TestSettingsThatAreNotFromGhost(t *testing.T) {
	for _, body := range []string{`<html>`, `{}`, `{"settings":null}`, `{"settings":"x"}`} {
		if _, err := read(t, connect(t, serveAll(t, places(body)).URL, adminKey)); err == nil {
			t.Errorf("%s: want an error", body)
		}
	}
}
