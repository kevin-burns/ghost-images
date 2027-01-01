package index

import (
	"database/sql"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"
	"time"

	"github.com/kevin-burns/ghost-images/internal/library"
)

var t0 = time.Date(2026, 10, 12, 8, 30, 0, 123e6, time.UTC)

func open(t *testing.T, path string) *Index {
	t.Helper()
	x, err := Open(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = x.Close() })
	return x
}

func apply(t *testing.T, x *Index, u library.Update) {
	t.Helper()
	u.Site, u.At = "https://b.example", t0
	if err := x.Apply(t.Context(), u); err != nil {
		t.Fatal(err)
	}
}

func use(url, alt string, role library.Role) library.ImageUse {
	return library.ImageUse{URL: url, Alt: alt, Caption: "c", Role: role}
}

func doc(id string, uses ...library.ImageUse) library.Document {
	return library.Document{ID: id, Kind: library.KindPost, Title: "T" + id, URL: "u" + id, Status: "published", UpdatedAt: t0, Images: uses}
}

func counts(t *testing.T, x *Index) map[string]int {
	t.Helper()
	images, err := x.Images(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]int{}
	for _, i := range images {
		out[i.URL] = i.Uses
	}
	return out
}

func TestNewIndexIsEmpty(t *testing.T) {
	x := open(t, filepath.Join(t.TempDir(), "i.db"))
	s, err := x.State(t.Context())
	if err != nil || !s.RefreshedAt.IsZero() || len(s.Documents) != 0 || s.Site != "" {
		t.Errorf("got %+v, %v", s, err)
	}
	c, err := x.Coverage(t.Context())
	if err != nil || c != (library.Coverage{}) {
		t.Errorf("got %+v, %v", c, err)
	}
}

func TestTheIndexSurvivesClosing(t *testing.T) {
	// A name with characters that mean something in a URI.
	path := filepath.Join(t.TempDir(), "new dir", "a #1 100%.db")
	d := doc("1", use("a", "A", library.RoleFeature), use("b", "", library.RoleContent), use("a", "other", library.RoleContent))
	d.Unread = "members only"
	x := open(t, path)
	apply(t, x, library.Update{SeesEverything: true, Put: []library.Document{d, {ID: "1", Kind: library.KindPage, UpdatedAt: t0}}})
	if err := x.Close(); err != nil {
		t.Fatal(err)
	}

	x = open(t, path)
	s, err := x.State(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	want := library.State{Site: "https://b.example", SeesEverything: true, RefreshedAt: t0, Documents: map[library.Ref]time.Time{
		{Kind: library.KindPost, ID: "1"}: t0, {Kind: library.KindPage, ID: "1"}: t0,
	}}
	if !reflect.DeepEqual(s, want) {
		t.Errorf("state: got %+v, want %+v", s, want)
	}
	c, err := x.Coverage(t.Context())
	if wantC := (library.Coverage{RefreshedAt: t0, SeesEverything: true, Documents: 2, Unread: 1}); err != nil || c != wantC {
		t.Errorf("coverage: got %+v, %v", c, err)
	}
	if got, want := counts(t, x), map[string]int{"a": 2, "b": 1}; !reflect.DeepEqual(got, want) {
		t.Errorf("images: got %v, want %v", got, want)
	}
	places, err := x.WhereUsed(t.Context(), "a")
	if err != nil {
		t.Fatal(err)
	}
	d.Images = nil
	if want := []library.Placement{
		{Document: d, Use: use("a", "A", library.RoleFeature)},
		{Document: d, Use: use("a", "other", library.RoleContent)},
	}; !reflect.DeepEqual(places, want) {
		t.Errorf("where used: got %+v, want %+v", places, want)
	}
}

func TestAllUsesInReadingOrder(t *testing.T) {
	x := open(t, filepath.Join(t.TempDir(), "i.db"))
	apply(t, x, library.Update{Put: []library.Document{
		doc("2", use("c", "", library.RoleContent)),
		doc("1", use("b", "", library.RoleFeature), use("a", "", library.RoleContent)),
	}})
	all, err := x.AllUses(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, p := range all {
		got = append(got, p.Document.ID+p.Use.URL)
	}
	if want := []string{"1b", "1a", "2c"}; !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestDocumentsIncludesThoseWithoutImages(t *testing.T) {
	x := open(t, filepath.Join(t.TempDir(), "i.db"))
	with, without := doc("1", use("a", "A", library.RoleFeature), use("b", "", library.RoleContent)), doc("2")
	apply(t, x, library.Update{Put: []library.Document{without, with}})
	got, err := x.Documents(t.Context())
	if want := []library.Document{with, without}; err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, %v; want %+v", got, err, want)
	}
}

func TestChangedAndRemovedDocuments(t *testing.T) {
	x := open(t, filepath.Join(t.TempDir(), "i.db"))
	apply(t, x, library.Update{Put: []library.Document{doc("1", use("a", "", library.RoleContent)), doc("2", use("b", "", library.RoleContent))}})
	apply(t, x, library.Update{Put: []library.Document{doc("1", use("c", "", library.RoleContent))}, Remove: []library.Ref{{Kind: library.KindPost, ID: "2"}}})
	// An image no post uses any more stays, with no uses: Ghost still has the file.
	if got, want := counts(t, x), map[string]int{"a": 0, "b": 0, "c": 1}; !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestAFailedUpdateChangesNothing(t *testing.T) {
	x := open(t, filepath.Join(t.TempDir(), "i.db"))
	apply(t, x, library.Update{Put: []library.Document{doc("1", use("a", "", library.RoleContent))}})
	bad := doc("2", use("b", "", library.RoleContent))
	bad.Kind = "neither" // refused by the database after the first change is made
	err := x.Apply(t.Context(), library.Update{Remove: []library.Ref{{Kind: library.KindPost, ID: "1"}}, Put: []library.Document{bad}})
	if err == nil {
		t.Fatal("want an error")
	}
	if got, want := counts(t, x), map[string]int{"a": 1}; !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestOriginals(t *testing.T) {
	x := open(t, filepath.Join(t.TempDir(), "i.db"))
	d := doc("1", use("a", "", library.RoleContent), use("b", "", library.RoleContent))
	apply(t, x, library.Update{Put: []library.Document{d}})
	if err := x.SetOriginals(t.Context(), map[string]string{"a": "a_o"}); err != nil {
		t.Fatal(err)
	}
	apply(t, x, library.Update{Put: []library.Document{d}}) // reading the post again keeps it
	got, err := x.Images(t.Context())
	if want := []library.Image{{URL: "a", Original: "a_o", Uses: 1}, {URL: "b", Uses: 1}}; err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, %v; want %+v", got, err, want)
	}
}

// Version 1 had no originals. Opening such a file keeps its contents.
func TestVersion1IsUpgraded(t *testing.T) {
	path := filepath.Join(t.TempDir(), "i.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(t.Context(), migrations[0]+"PRAGMA user_version = 1; INSERT INTO images (url) VALUES ('a')"); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	for range 2 { // the second time there is nothing left to do
		x := open(t, path)
		got, err := x.Images(t.Context())
		if want := []library.Image{{URL: "a"}}; err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("got %+v, %v", got, err)
		}
		if found, err := x.Search(t.Context(), "a"); err != nil || len(found) != 1 {
			t.Errorf("search: got %+v, %v", found, err)
		}
		if err := x.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestOpenRefusesOtherFiles(t *testing.T) {
	for name, setup := range map[string]string{
		"a newer version":   "PRAGMA user_version = 999",
		"another program's": "CREATE TABLE theirs (x)",
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "i.db")
			db, err := sql.Open("sqlite", path)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := db.ExecContext(t.Context(), setup); err != nil {
				t.Fatal(err)
			}
			if err := db.Close(); err != nil {
				t.Fatal(err)
			}
			if x, err := Open(t.Context(), path); err == nil {
				_ = x.Close()
				t.Error("want an error")
			}
		})
	}
	path := filepath.Join(t.TempDir(), "text.db")
	if err := os.WriteFile(path, []byte("this is not a database, it is a text file"), 0o600); err != nil {
		t.Fatal(err)
	}
	if x, err := Open(t.Context(), path); err == nil {
		_ = x.Close()
		t.Error("a text file: want an error")
	}
}

// The index holds the titles of drafts.
func TestOnlyTheOwnerCanReadTheIndex(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows does not use these permission bits")
	}
	dir := filepath.Join(t.TempDir(), "data")
	x := open(t, filepath.Join(dir, "i.db"))
	apply(t, x, library.Update{Put: []library.Document{doc("1")}})
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		info, err := e.Info()
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0o600 {
			t.Errorf("%s has mode %o", e.Name(), info.Mode().Perm())
		}
	}
	if info, err := os.Stat(dir); err != nil || info.Mode().Perm() != 0o700 {
		t.Errorf("directory: %v, %v", info.Mode(), err)
	}
}

func TestSearch(t *testing.T) {
	x := open(t, filepath.Join(t.TempDir(), "i.db"))
	boats := library.ImageUse{URL: "https://b/2026/10/harbour-dawn_wide.jpg", Alt: "Fishing boats at the Fährhafen", Caption: "Photo by Ana", Role: library.RoleContent}
	again := library.ImageUse{URL: boats.URL, Alt: "Nets", Role: library.RoleFeature}
	spaced := library.ImageUse{URL: "https://b/2026/10/red%20barn.jpg", Role: library.RoleContent}
	apply(t, x, library.Update{Put: []library.Document{doc("1", boats, spaced), doc("2", again)}})
	search := func(words string) []string {
		t.Helper()
		found, err := x.Search(t.Context(), words)
		if err != nil {
			t.Fatalf("%q: %v", words, err)
		}
		var out []string
		for _, i := range found {
			out = append(out, i.URL)
		}
		return out
	}
	for words, want := range map[string]string{
		"boats": boats.URL, "BOAT": boats.URL, "fahrhafen": boats.URL, "ana": boats.URL,
		"harbour": boats.URL, "harbour-dawn": boats.URL, "wide": boats.URL,
		"ana nets dawn": boats.URL, // from two uses and the file name
		"barn":          spaced.URL, "red barn.jpg": spaced.URL,
		"boats barn": "", "lighthouse": "", "2026": "", "oats": "",
		// Nothing that is typed is taken as an instruction to SQLite.
		`"`: "", `boats"`: boats.URL, "boats*": boats.URL, "boats OR barn": "", "alt:boats": "", "NOT": "", "- ( )": "", "": "",
	} {
		got := search(words)
		if want == "" && len(got) != 0 || want != "" && !reflect.DeepEqual(got, []string{want}) {
			t.Errorf("%q: got %v, want %q", words, got, want)
		}
	}

	// Words go when their use goes, and the file name stays.
	apply(t, x, library.Update{Put: []library.Document{doc("1", spaced)}, Remove: []library.Ref{{Kind: library.KindPost, ID: "2"}}})
	if got := search("boats"); got != nil {
		t.Errorf("still found by an old alt text: %v", got)
	}
	found, err := x.Search(t.Context(), "harbour")
	if err != nil || len(found) != 1 || found[0].Uses != 0 {
		t.Errorf("unused image: got %+v, %v", found, err)
	}
}

func TestDecorativeMarksSurviveARefresh(t *testing.T) {
	path := filepath.Join(t.TempDir(), "i.db")
	x := open(t, path)
	apply(t, x, library.Update{Put: []library.Document{doc("1", use("a", "", library.RoleContent), use("b", "", library.RoleContent))}})
	marked := func() (out []string) {
		t.Helper()
		images, err := x.Images(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		for _, i := range images {
			if i.Decorative {
				out = append(out, i.URL)
			}
		}
		return out
	}
	set := func(url string, on bool) {
		t.Helper()
		if err := x.SetDecorative(t.Context(), url, on); err != nil {
			t.Fatal(err)
		}
	}
	set("a", true)
	set("a", true) // again is fine
	set("b", true)
	set("b", false)
	set("b", false)
	if got := marked(); !reflect.DeepEqual(got, []string{"a"}) {
		t.Fatalf("got %v", got)
	}
	// The image leaves the post and comes back, in another run of the program.
	apply(t, x, library.Update{Remove: []library.Ref{{Kind: library.KindPost, ID: "1"}}})
	if err := x.Close(); err != nil {
		t.Fatal(err)
	}
	x = open(t, path)
	apply(t, x, library.Update{Put: []library.Document{doc("1", use("a", "", library.RoleContent))}})
	if got := marked(); !reflect.DeepEqual(got, []string{"a"}) {
		t.Errorf("after a refresh: got %v", got)
	}
	if found, err := x.Search(t.Context(), "a"); err != nil || len(found) != 1 || !found[0].Decorative {
		t.Errorf("search: got %+v, %v", found, err)
	}
	if err := x.SetDecorative(t.Context(), "unknown", true); err == nil {
		t.Error("marked an image that is not in the index")
	}
}
