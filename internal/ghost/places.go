package ghost

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/kevin-burns/ghost-images/internal/library"
)

// siteID is the id of the one document that stands for the settings of the site.
const siteID = "site"

// whole is the id of a document that stands for a resource the key may not read. No Ghost id
// looks like it.
const whole = "all"

const mayNotRead = "the role of this key may not read it"

// places are the resources besides posts and pages that have images. Ghost has the staff under
// two names.
func (c *Client) places() []resource {
	authors := "authors"
	if c.key.isAdmin() {
		authors = "users"
	}
	return []resource{{"tags", library.KindTag}, {authors, library.KindAuthor}, {"newsletters", library.KindNewsletter}}
}

func forbidden(err error) bool {
	se, ok := errors.AsType[*statusError](err)
	return ok && se.code == http.StatusForbidden
}

// place is the document for a tag, an author or a newsletter on the site at base. Older versions
// of Ghost stored author photos without the https.
func (it item) place(kind library.Kind, base string) library.Document {
	var found uses
	found.add(it.FeatureImage, "", "", library.RoleTag)
	found.add(it.ProfileImage, "", "", library.RoleProfile)
	found.add(it.CoverImage, "", "", library.RoleCover)
	found.add(it.HeaderImage, "", "", library.RoleHeader)
	found.add(it.OGImage, "", "", library.RoleOpenGraph)
	found.add(it.TwitterImage, "", "", library.RoleTwitter)
	found.resolve(base + "/")
	return library.Document{ID: it.ID, Kind: kind, Title: it.Name, URL: it.URL, UpdatedAt: it.UpdatedAt, Images: found}
}

// siteImages are the settings that hold an image, and what each is for.
var siteImages = []struct {
	key  string
	role library.Role
}{
	{"logo", library.RoleLogo},
	{"icon", library.RoleIcon},
	{"cover_image", library.RoleCover},
	{"og_image", library.RoleOpenGraph},
	{"twitter_image", library.RoleTwitter},
	{"portal_button_icon", library.RoleIcon},
}

// site reads the images in the settings. Settings have no time of change.
func (c *Client) site(ctx context.Context) (library.Document, error) {
	d := library.Document{ID: siteID, Kind: library.KindSite, Title: "site settings", URL: c.base + "/"}
	body, err := c.get(ctx, "settings", url.Values{})
	if forbidden(err) {
		d.Unread = mayNotRead
		return d, nil
	}
	if err != nil {
		return library.Document{}, err
	}
	values, err := settings(body)
	if err != nil {
		return library.Document{}, err
	}
	if values["title"] != "" {
		d.Title = values["title"]
	}
	var found uses
	for _, s := range siteImages {
		// The icon of the sign-up button can also be the name of one that Ghost has.
		if v := values[s.key]; strings.Contains(v, "/") {
			found.add(v, "", "", s.role)
		}
	}
	found.resolve(d.URL)
	d.Images = found
	return d, nil
}

// settings returns the settings that are text. The Admin API sends a list, the Content API an
// object.
func settings(body []byte) (map[string]string, error) {
	var got struct {
		Settings json.RawMessage `json:"settings"`
	}
	if err := json.Unmarshal(body, &got); err != nil {
		return nil, err
	}
	if string(got.Settings) == "null" {
		got.Settings = nil
	}
	raw := map[string]json.RawMessage{}
	var list []struct {
		Key   string          `json:"key"`
		Value json.RawMessage `json:"value"`
	}
	if json.Unmarshal(got.Settings, &list) == nil {
		for _, s := range list {
			raw[s.Key] = s.Value
		}
	} else if json.Unmarshal(got.Settings, &raw) != nil {
		return nil, errors.New("the answer has no settings, so it may not be from Ghost")
	}
	out := map[string]string{}
	for key, value := range raw {
		var text string
		if json.Unmarshal(value, &text) == nil {
			out[key] = text
		}
	}
	return out, nil
}
