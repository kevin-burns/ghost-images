package web

import (
	"context"
	"net/http"
	"net/url"
	"path"
	"strings"
)

// lookSetting is where the index keeps the colours of the app, for the same reason as
// shortcutSetting.
const lookSetting = "look"

// looks are the colours to choose from. The first follows the computer.
var looks = []string{"auto", "light", "dark"}

// lookOr returns name if it is one of the looks, and else the first.
func lookOr(name string) string {
	for _, l := range looks {
		if l == name {
			return l
		}
	}
	return looks[0]
}

// look is the chosen one. A page is not worth losing over it, so an error means the first.
func look(ctx context.Context, idx Index) string {
	name, err := idx.Setting(ctx, lookSetting)
	if err != nil {
		return looks[0]
	}
	return lookOr(name)
}

func (s *Server) setLook(r *http.Request) (answer, error) {
	idx, _, err := s.library(r)
	if err != nil {
		return answer{}, err
	}
	return goTo(inside(r.PostForm.Get("to"))), idx.SetSetting(r.Context(), lookSetting, lookOr(r.PostForm.Get("look")))
}

// inside returns address if it is a path of the app, and else the front page.
func inside(address string) string {
	u, err := url.Parse(address)
	if err != nil || u.Scheme != "" || u.Host != "" || !strings.HasPrefix(u.Path, "/") || path.Clean(u.Path) != u.Path {
		return "/"
	}
	return u.RequestURI()
}
