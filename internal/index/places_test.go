package index

import (
	"database/sql"
	"path/filepath"
	"testing"

	"github.com/kevin-burns/ghost-images/internal/library"
)

// An index of v0.1.0 has the owner's decisions and writes, so the upgrade must lose nothing.
func TestTheIndexOfTheFirstReleaseIsUpgraded(t *testing.T) {
	path := filepath.Join(t.TempDir(), "i.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	script := ""
	for _, m := range migrations[:6] {
		script += m
	}
	script += `INSERT INTO refresh VALUES (1, 'https://b.example', 1, '2026-10-12T08:00:00Z');
		INSERT INTO documents VALUES ('post', '1', 'T1', 'u1', 'published', '2026-10-12T08:00:00Z', ''), ('page', '1', 'P', 'u2', 'draft', '2026-10-12T08:00:00Z', 'why');
		INSERT INTO images (id, url, original) VALUES (1, 'a', 'a_o'), (2, 'b', '');
		INSERT INTO uses VALUES ('post', '1', 0, 1, 'feature', 'A', 'C'), ('post', '1', 1, 2, 'content', '', ''), ('page', '1', 0, 1, 'content', '', '');
		INSERT INTO decorative VALUES (2);
		INSERT INTO suggestions VALUES (1, 'post', '1', 2, 'content', 'B', 'test', '2026-10-12T08:00:00Z', 'accepted');
		INSERT INTO records VALUES (1, 'post', '1', 'T1', 'u1', 'published', '2026-10-12T08:00:00Z', 'done', 0, 0, 1);
		INSERT INTO record_edits VALUES (1, 0, 'a', 'feature', '', 'A');
		INSERT INTO record_copies VALUES (1, CAST('before' AS BLOB));
		PRAGMA user_version = 6;`
	if _, err := db.ExecContext(t.Context(), script); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	for range 2 { // the second time there is nothing to upgrade
		x, err := Open(t.Context(), path)
		if err != nil {
			t.Fatal(err)
		}
		uses, err := x.AllUses(t.Context())
		if err != nil || len(uses) != 3 || uses[1].Document.Title != "T1" || uses[1].Use.Alt != "A" || uses[1].Use.Caption != "C" {
			t.Errorf("uses: %+v, %v", uses, err)
		}
		images, err := x.Images(t.Context())
		if err != nil || len(images) != 2 || images[0].Original != "a_o" || images[0].Uses != 2 || !images[1].Decorative {
			t.Errorf("images: %+v, %v", images, err)
		}
		made, err := x.Suggestions(t.Context())
		if err != nil || len(made) != 1 || made[0].Text != "B" {
			t.Errorf("suggestions: %+v, %v", made, err)
		}
		var copied string
		if err := x.db.QueryRowContext(t.Context(), `SELECT copy FROM record_copies JOIN record_edits USING (record)`).Scan(&copied); err != nil || copied != "before" {
			t.Errorf("the copy from before a write: %q, %v", copied, err)
		}
		c, err := x.Coverage(t.Context())
		if err != nil || c.BeyondPosts || c.Documents != 2 || c.Unread != 1 || c.ProvesUnused() {
			t.Errorf("coverage: %+v, %v", c, err)
		}
		if err := x.Close(); err != nil {
			t.Fatal(err)
		}
	}

	x, err := Open(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = x.Close() })
	site := library.Document{ID: "site", Kind: library.KindSite, Title: "S", Images: []library.ImageUse{use("b", "", library.RoleLogo)}}
	apply(t, x, library.Update{SeesEverything: true, Put: []library.Document{site}, Remove: []library.Ref{{Kind: library.KindPost, ID: "1"}, {Kind: library.KindPage, ID: "1"}}})
	images, err := x.Images(t.Context())
	if err != nil || images[0].Uses != 0 || images[1].Uses != 1 {
		t.Errorf("after the posts are gone: %+v, %v", images, err)
	}
	if c, err := x.Coverage(t.Context()); err != nil || !c.BeyondPosts || c.Documents != 0 || !c.ProvesUnused() {
		t.Errorf("coverage: %+v, %v", c, err)
	}
}
