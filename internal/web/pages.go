package web

import (
	"bytes"
	"embed"
	"errors"
	"fmt"
	"html/template"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/kevin-burns/altsheet/internal/library"
	"github.com/kevin-burns/altsheet/internal/version"
)

//go:embed templates
var templates embed.FS

// parsePages reads the templates of each page, inside the layout they share.
func (s *Server) parsePages() map[string]*template.Template {
	funcs := template.FuncMap{
		"web": webAddress, "role": roleName, "count": count, "when": when, "base": library.FileName,
		"undoing": undoPath,
		"copied":  func(id int64) string { return fmt.Sprintf("/history/%d/copy", id) },
		"option":  func(name, on, text, button string) option { return option{name, on, text, button} },
		"lower":   strings.ToLower, "middle": middle,
		// at is the address of a path of the app. Every link, form and asset goes through it.
		"at": func(path string) string { return s.prefix + path },
		// thumb is a small picture to stand beside the name of the image.
		"thumb": func(address string) picture {
			p := s.picture(address, "", true)
			p.Alt = ""
			return p
		},
		// last is the number of the last of n entries that begin at first.
		"last": func(first, n int) int { return first + n - 1 },
	}
	base := template.Must(template.New("layout.html").Funcs(funcs).ParseFS(templates, "templates/layout.html", "templates/parts.html"))
	out := map[string]*template.Template{}
	for _, name := range []string{"library", "image", "refresh", "audits", "alt-text", "social-cards", "external-images",
		"broken-images", "duplicates", "review", "suggestions", "suggest", "confirm", "run", "empty", "error",
		"changes", "changes-confirm", "changes-run", "history", "undo"} {
		out[name] = template.Must(template.Must(base.Clone()).ParseFS(templates, "templates/"+name+".html"))
	}
	return out
}

// view is what every page has, and the Data of its own.
type view struct {
	Title, Tab, Site string
	// Look is the chosen colours, one of Looks, and Here the page to come back to after a change.
	// Looks is empty while there is no index to keep the choice.
	Look, Here string
	Looks      []string
	// Work is the work that goes on, if any.
	Work *status
	// Reload is set on the page of running work, which reloads itself without a script.
	Reload bool
	Data   any
	// Write is set if the app may write to the site, and Writing while it does.
	Write, Writing bool
	Build          version.Build
}

// option is a choice for the next run, with the button that makes or unmakes it.
type option struct{ Name, On, Text, Button string }

// answer is what a handler wants shown: a page, or else the address to go to.
type answer struct {
	page string
	code int
	view view
	goTo string
}

func show(page, title, tab string, data any) answer {
	return answer{page: page, code: http.StatusOK, view: view{Title: title, Tab: tab, Data: data}}
}

func goTo(address string) answer { return answer{goTo: address} }

// problem is an error with the status it should answer with.
type problem struct {
	code int
	error
}

func notFound(what string) error { return problem{http.StatusNotFound, errors.New(what)} }

// page turns a handler into a page, and its error into one.
func (s *Server) page(handle func(*http.Request) (answer, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var a answer
		var err error
		if r.Method == http.MethodPost {
			if formErr := r.ParseForm(); formErr != nil {
				code := http.StatusBadRequest
				if _, ok := errors.AsType[*http.MaxBytesError](formErr); ok {
					code = http.StatusRequestEntityTooLarge
				}
				err = problem{code, errors.New("the form cannot be read")}
			}
		}
		if err == nil {
			a, err = handle(r)
		}
		if err != nil {
			a = s.failure(r, err)
		}
		if a.goTo != "" {
			http.Redirect(w, r, s.prefix+a.goTo, http.StatusSeeOther)
			return
		}
		s.render(w, r, a)
	}
}

type errorData struct {
	Reason string
	// Busy is set if other work is in the way.
	Busy bool
}

// failure is the page for an error.
func (s *Server) failure(r *http.Request, err error) answer {
	code := http.StatusInternalServerError
	if p, ok := errors.AsType[problem](err); ok {
		code = p.code
	}
	_, busy := errors.AsType[busyError](err)
	if busy {
		code = http.StatusConflict
	}
	if errors.Is(err, errUnread) {
		// Not a failure: the page offers to read the site.
		code = http.StatusOK
		if r.Method == http.MethodPost {
			code = http.StatusConflict
		}
		a := show("empty", "No index yet", "", nil)
		a.code = code
		return a
	}
	a := show("error", "That did not work", "", errorData{s.reason(err), busy})
	a.code = code
	return a
}

func (s *Server) render(w http.ResponseWriter, r *http.Request, a answer) {
	a.view.Build, a.view.Write = s.cfg.Build, s.cfg.Editor != nil
	if work, ok := s.jobs.current(); ok && work.Running() {
		a.view.Work, a.view.Writing = &work, work.Kind == writes
		a.view.Reload = work.Path() == r.URL.Path
	}
	a.view.Look, a.view.Here = looks[0], "/"
	if r.Method == http.MethodGet {
		a.view.Here = r.URL.RequestURI()
	}
	if idx, err := s.open(r.Context(), false); err == nil {
		a.view.Look = look(r.Context(), idx)
		if state, err := idx.State(r.Context()); err == nil {
			if u, err := url.Parse(state.Site); err == nil {
				a.view.Site = u.Host + u.Path
			}
			if !state.RefreshedAt.IsZero() {
				a.view.Looks = looks
			}
		}
	}
	var out bytes.Buffer
	if err := s.pages[a.page].Execute(&out, a.view); err != nil {
		http.Error(w, "The page cannot be shown: "+s.reason(err), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(a.code)
	_, _ = w.Write(out.Bytes()) // a browser that has gone is no failure
}

// errUnread means that the site has not been read yet.
var errUnread = errors.New("your site has not been read yet")

// library returns the index once it holds something.
func (s *Server) library(r *http.Request) (Index, library.Coverage, error) {
	idx, err := s.open(r.Context(), false)
	if errors.Is(err, ErrNoIndex) {
		return nil, library.Coverage{}, errUnread
	}
	if err != nil {
		return nil, library.Coverage{}, err
	}
	cov, err := idx.Coverage(r.Context())
	if err == nil && cov.RefreshedAt.IsZero() {
		err = errUnread // the first refresh failed after it created the file
	}
	return idx, cov, err
}

// pageSize is how many entries a long list shows at once.
const pageSize = 60

// paged is one page of a long list.
type paged[T any] struct {
	Items []T
	// First is the position of the first item in the whole list, counted from 1.
	First, Total int
	Number, Last int
	// Previous and Next are the addresses of the neighbouring pages, empty if there is none.
	Previous, Next string
}

// paginate returns the page of all that the request asks for with the parameter name.
func paginate[T any](r *http.Request, name string, all []T) paged[T] {
	last := max(1, (len(all)+pageSize-1)/pageSize)
	n, _ := strconv.Atoi(r.URL.Query().Get(name)) // anything else means the first page
	n = min(max(n, 1), last)
	from := (n - 1) * pageSize
	p := paged[T]{Items: all[from:min(from+pageSize, len(all))], First: from + 1, Total: len(all), Number: n, Last: last}
	link := func(to int) string {
		q := r.URL.Query()
		q.Set(name, strconv.Itoa(to))
		return (&url.URL{Path: r.URL.Path, RawQuery: q.Encode()}).String()
	}
	if n > 1 {
		p.Previous = link(n - 1)
	}
	if n < last {
		p.Next = link(n + 1)
	}
	return p
}

// picture is an image to show.
type picture struct {
	// Src is empty if the address is not one a picture can be loaded from.
	Src string
	// Full is the address to load if the small copy fails, empty if Src is the full one.
	Full, Alt, Name string
}

func (s *Server) picture(address, alt string, small bool) picture {
	p := picture{Alt: alt, Name: library.FileName(address)}
	if p.Alt == "" {
		p.Alt = p.Name
	}
	if !webAddress(address) {
		return p
	}
	p.Src = address
	if small {
		if src := s.cfg.Thumbnail(address); src != address {
			p.Src, p.Full = src, address
		}
	}
	return p
}

// webAddress reports whether an address from the site may be a link or a picture.
func webAddress(address string) bool {
	u, err := url.Parse(address)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}

// fromLibrary is what an image page keeps of the library it was opened from.
func fromLibrary(v url.Values) url.Values {
	kept := url.Values{}
	for _, name := range []string{"filter", "q", "page"} {
		if value := v.Get(name); value != "" {
			kept.Set(name, value)
		}
	}
	return kept
}

func imagePath(imageURL string, from url.Values) string {
	q := fromLibrary(from)
	q.Set("i", imageURL)
	return "/image?" + q.Encode()
}

// nameParts are the start of a long name, which may be cut short, and its end, which tells
// the files of a camera apart.
type nameParts struct{ Head, Tail string }

func middle(name string) nameParts {
	const tail = 10
	r := []rune(name)
	if len(r) <= tail {
		return nameParts{Tail: name}
	}
	return nameParts{string(r[:len(r)-tail]), string(r[len(r)-tail:])}
}

func roleName(r library.Role) string {
	switch r {
	case library.RoleFeature:
		return "feature image"
	case library.RoleOpenGraph:
		return "Facebook card"
	case library.RoleTwitter:
		return "X card"
	case library.RoleContent:
		return "in the text"
	case library.RoleCard:
		return "card image"
	case library.RoleLinkPreview:
		return "link preview"
	case library.RoleTag:
		return "tag image"
	case library.RoleProfile:
		return "author photo"
	case library.RoleCover:
		return "cover image"
	case library.RoleHeader:
		return "newsletter header"
	case library.RoleLogo:
		return "site logo"
	case library.RoleIcon:
		return "site icon"
	}
	return string(r)
}

// count is a number with its noun, such as "1 image" or "3 images".
func count(n int, noun string) string {
	if n != 1 {
		one, rest, _ := strings.Cut(noun, " ")
		if one == "post" && rest == "and page" {
			noun = "posts and pages"
		} else {
			noun += "s"
		}
	}
	return fmt.Sprintf("%d %s", n, noun)
}

func when(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.Local().Format("2006-01-02 15:04")
}
