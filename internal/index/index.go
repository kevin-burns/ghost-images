// Package index keeps the library in a SQLite file.
package index

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"github.com/kevin-burns/ghost-images/internal/change"
	"github.com/kevin-burns/ghost-images/internal/library"
	"github.com/kevin-burns/ghost-images/internal/suggest"
	_ "modernc.org/sqlite" // the "sqlite" driver, without cgo
)

// migrations bring a file from each version to the next. The version is their number, and it is
// stored in the file. Only ever add to the end: released versions have run the earlier ones.
//
// Uses are deleted with their document. Images are not deleted with their last use: the file
// is still on the site, and that is how an unused image is found.
var migrations = []string{`
CREATE TABLE refresh (
	only_row        INTEGER PRIMARY KEY CHECK (only_row = 1),
	site            TEXT NOT NULL,
	sees_everything INTEGER NOT NULL,
	at              TEXT NOT NULL
) STRICT;
CREATE TABLE documents (
	kind       TEXT NOT NULL CHECK (kind IN ('post', 'page')),
	id         TEXT NOT NULL,
	title      TEXT NOT NULL,
	url        TEXT NOT NULL,
	status     TEXT NOT NULL,
	updated_at TEXT NOT NULL,
	unread     TEXT NOT NULL,
	PRIMARY KEY (kind, id)
) STRICT;
CREATE TABLE images (
	id  INTEGER PRIMARY KEY,
	url TEXT NOT NULL UNIQUE
) STRICT;
CREATE TABLE uses (
	kind     TEXT NOT NULL,
	document TEXT NOT NULL,
	position INTEGER NOT NULL,
	image    INTEGER NOT NULL REFERENCES images (id),
	role     TEXT NOT NULL,
	alt      TEXT NOT NULL,
	caption  TEXT NOT NULL,
	PRIMARY KEY (kind, document, position),
	FOREIGN KEY (kind, document) REFERENCES documents (kind, id) ON DELETE CASCADE
) STRICT;
CREATE INDEX uses_by_image ON uses (image);
`, `
-- Empty until it is known. Equal to url if the site keeps no other file.
ALTER TABLE images ADD COLUMN original TEXT NOT NULL DEFAULT '';
`, `
-- One row for each image, with the same rowid, made from the other tables by fillWords.
CREATE VIRTUAL TABLE words USING fts5 (name, alt, caption, tokenize = 'unicode61 remove_diacritics 2');
`, `
-- What the owner decided. Ghost does not know it, so a refresh must never delete from here.
CREATE TABLE decorative (image INTEGER PRIMARY KEY REFERENCES images (id)) STRICT;
`, `
-- Also the owner's. There is no reference to documents, because a refresh replaces their rows.
CREATE TABLE suggestions (
	id       INTEGER PRIMARY KEY,
	kind     TEXT NOT NULL,
	document TEXT NOT NULL,
	image    INTEGER NOT NULL REFERENCES images (id),
	role     TEXT NOT NULL,
	text     TEXT NOT NULL,
	made_by  TEXT NOT NULL,
	at       TEXT NOT NULL,
	state    TEXT NOT NULL CHECK (state IN ('open', 'accepted', 'rejected')),
	UNIQUE (kind, document, image, role)
) STRICT;
CREATE TABLE settings (name TEXT PRIMARY KEY, value TEXT NOT NULL) STRICT;
`, `
-- The writes to the site, each with a copy of the document from before. The site does not keep
-- them for us, so a refresh must never delete from here, and there is no reference to documents.
CREATE TABLE records (
	id       INTEGER PRIMARY KEY,
	kind     TEXT NOT NULL,
	document TEXT NOT NULL,
	title    TEXT NOT NULL,
	url      TEXT NOT NULL,
	status   TEXT NOT NULL,
	at       TEXT NOT NULL,
	state    TEXT NOT NULL CHECK (state IN ('started', 'done', 'failed')),
	undoes   INTEGER NOT NULL,
	cards    INTEGER NOT NULL CHECK (cards IN (0, 1)),
	places   INTEGER NOT NULL
) STRICT;
CREATE TABLE record_edits (
	record   INTEGER NOT NULL REFERENCES records (id),
	position INTEGER NOT NULL,
	image    TEXT NOT NULL,
	role     TEXT NOT NULL,
	old      TEXT NOT NULL,
	new      TEXT NOT NULL,
	PRIMARY KEY (record, position)
) STRICT;
CREATE TABLE record_copies (
	record INTEGER PRIMARY KEY REFERENCES records (id),
	copy   BLOB NOT NULL
) STRICT;
`, `
-- More kinds of document. SQLite cannot change a CHECK, so both tables are made again. Renaming
-- the new documents table also changes the reference to it.
CREATE TABLE new_documents (
	kind       TEXT NOT NULL CHECK (kind IN ('post', 'page', 'tag', 'author', 'newsletter', 'site')),
	id         TEXT NOT NULL,
	title      TEXT NOT NULL,
	url        TEXT NOT NULL,
	status     TEXT NOT NULL,
	updated_at TEXT NOT NULL,
	unread     TEXT NOT NULL,
	PRIMARY KEY (kind, id)
) STRICT;
INSERT INTO new_documents SELECT kind, id, title, url, status, updated_at, unread FROM documents;
CREATE TABLE new_uses (
	kind     TEXT NOT NULL,
	document TEXT NOT NULL,
	position INTEGER NOT NULL,
	image    INTEGER NOT NULL REFERENCES images (id),
	role     TEXT NOT NULL,
	alt      TEXT NOT NULL,
	caption  TEXT NOT NULL,
	PRIMARY KEY (kind, document, position),
	FOREIGN KEY (kind, document) REFERENCES new_documents (kind, id) ON DELETE CASCADE
) STRICT;
INSERT INTO new_uses SELECT kind, document, position, image, role, alt, caption FROM uses;
DROP TABLE uses;
DROP TABLE documents;
ALTER TABLE new_documents RENAME TO documents;
ALTER TABLE new_uses RENAME TO uses;
CREATE INDEX uses_by_image ON uses (image);
`}

// Index is an open index file.
type Index struct{ db *sql.DB }

var (
	_ library.Index  = (*Index)(nil)
	_ suggest.Store  = (*Index)(nil)
	_ change.History = (*Index)(nil)
)

// Open opens the index at path, and creates it and its directory if needed. Only the owner
// can read what it creates, because an index holds the titles of drafts.
func Open(ctx context.Context, path string) (*Index, error) {
	path, err := filepath.Abs(path)
	if err != nil {
		return nil, fmt.Errorf("index path: %w", err)
	}
	if err := create(path); err != nil {
		return nil, fmt.Errorf("create index: %w", err)
	}
	slashed := filepath.ToSlash(path)
	if !strings.HasPrefix(slashed, "/") {
		slashed = "/" + slashed // C:/x becomes /C:/x in a file address
	}
	u := url.URL{Scheme: "file", Path: slashed, RawQuery: url.Values{
		"_pragma": {"busy_timeout(5000)", "foreign_keys(1)"},
		"_txlock": {"immediate"},
	}.Encode()}
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, fmt.Errorf("open index: %w", err)
	}
	x := &Index{db}
	if err := x.prepare(ctx); err != nil {
		return nil, errors.Join(fmt.Errorf("open index %s: %w", path, err), db.Close())
	}
	return x, nil
}

// create makes an empty file with private permissions; SQLite would use the default ones.
func create(path string) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	f, err := root.OpenFile(filepath.Base(path), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return errors.Join(err, root.Close())
	}
	return errors.Join(f.Close(), root.Close())
}

// Close closes the file.
func (x *Index) Close() error { return x.db.Close() }

// prepare creates or upgrades the schema and refuses a file it does not know.
func (x *Index) prepare(ctx context.Context) error {
	return x.inTx(ctx, func(tx *sql.Tx) error {
		var found, tables int
		if err := tx.QueryRowContext(ctx, `PRAGMA user_version`).Scan(&found); err != nil {
			return err
		}
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM sqlite_schema`).Scan(&tables); err != nil {
			return err
		}
		switch {
		case found == len(migrations):
			return nil
		case found > len(migrations):
			return errors.New("it was made by a newer ghost-images")
		case found < 0 || (found == 0 && tables != 0):
			return errors.New("it is not a ghost-images index")
		}
		for _, m := range migrations[found:] {
			if _, err := tx.ExecContext(ctx, m); err != nil {
				return err
			}
		}
		if err := fillWords(ctx, tx); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version = %d", len(migrations)))
		return err
	})
}

func (x *Index) inTx(ctx context.Context, do func(*sql.Tx) error) error {
	tx, err := x.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if err := do(tx); err != nil {
		return errors.Join(err, tx.Rollback())
	}
	return tx.Commit()
}

// each runs a query and calls scan for every row.
func (x *Index) each(ctx context.Context, scan func(*sql.Rows) error, query string, args ...any) error {
	return each(ctx, x.db, scan, query, args...)
}

type querier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

func each(ctx context.Context, q querier, scan func(*sql.Rows) error, query string, args ...any) (err error) {
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	for rows.Next() {
		if err := scan(rows); err != nil {
			return err
		}
	}
	return rows.Err()
}

func stamp(t time.Time) string { return t.UTC().Format(time.RFC3339Nano) }

// State implements library.Index.
func (x *Index) State(ctx context.Context) (library.State, error) {
	var s library.State
	var at string
	err := x.db.QueryRowContext(ctx, `SELECT site, sees_everything, at FROM refresh`).Scan(&s.Site, &s.SeesEverything, &at)
	if errors.Is(err, sql.ErrNoRows) {
		return library.State{}, nil
	}
	if err != nil {
		return library.State{}, fmt.Errorf("read index: %w", err)
	}
	if s.RefreshedAt, err = time.Parse(time.RFC3339Nano, at); err != nil {
		return library.State{}, fmt.Errorf("read index: %w", err)
	}
	s.Documents = map[library.Ref]time.Time{}
	err = x.each(ctx, func(r *sql.Rows) error {
		var ref library.Ref
		if err := r.Scan(&ref.Kind, &ref.ID, &at); err != nil {
			return err
		}
		t, err := time.Parse(time.RFC3339Nano, at)
		s.Documents[ref] = t
		return err
	}, `SELECT kind, id, updated_at FROM documents`)
	if err != nil {
		return library.State{}, fmt.Errorf("read index: %w", err)
	}
	return s, nil
}

// Apply implements library.Index.
func (x *Index) Apply(ctx context.Context, u library.Update) error {
	err := x.inTx(ctx, func(tx *sql.Tx) error {
		for _, ref := range u.Remove {
			if err := remove(ctx, tx, ref); err != nil {
				return err
			}
		}
		for _, d := range u.Put {
			if err := put(ctx, tx, d); err != nil {
				return fmt.Errorf("%s %s: %w", d.Kind, d.ID, err)
			}
		}
		if err := fillWords(ctx, tx); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO refresh VALUES (1, ?, ?, ?)`, u.Site, u.SeesEverything, stamp(u.At))
		return err
	})
	if err != nil {
		return fmt.Errorf("update index: %w", err)
	}
	return nil
}

// SetOriginals implements library.Index.
func (x *Index) SetOriginals(ctx context.Context, originals map[string]string) error {
	err := x.inTx(ctx, func(tx *sql.Tx) error {
		for imageURL, original := range originals {
			if _, err := tx.ExecContext(ctx, `UPDATE images SET original = ? WHERE url = ?`, original, imageURL); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("record original images: %w", err)
	}
	return nil
}

// SetDecorative records or removes the decision that an image needs no alt text.
func (x *Index) SetDecorative(ctx context.Context, imageURL string, on bool) error {
	err := x.inTx(ctx, func(tx *sql.Tx) error {
		var id int64
		err := tx.QueryRowContext(ctx, `SELECT id FROM images WHERE url = ?`, imageURL).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) {
			return errors.New("the image is not in the index")
		}
		if err != nil {
			return err
		}
		query := `DELETE FROM decorative WHERE image = ?`
		if on {
			query = `INSERT INTO decorative VALUES (?) ON CONFLICT DO NOTHING`
		}
		_, err = tx.ExecContext(ctx, query, id)
		return err
	})
	if err != nil {
		return fmt.Errorf("mark %s: %w", imageURL, err)
	}
	return nil
}

func remove(ctx context.Context, tx *sql.Tx, ref library.Ref) error {
	_, err := tx.ExecContext(ctx, `DELETE FROM documents WHERE kind = ? AND id = ?`, ref.Kind, ref.ID)
	return err
}

func put(ctx context.Context, tx *sql.Tx, d library.Document) error {
	// Its old uses go with it.
	if err := remove(ctx, tx, d.Ref()); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO documents (kind, id, title, url, status, updated_at, unread) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		d.Kind, d.ID, d.Title, d.URL, d.Status, stamp(d.UpdatedAt), d.Unread); err != nil {
		return err
	}
	for i, use := range d.Images {
		if _, err := tx.ExecContext(ctx, `INSERT INTO images (url) VALUES (?) ON CONFLICT DO NOTHING`, use.URL); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO uses (kind, document, position, image, role, alt, caption)
			VALUES (?, ?, ?, (SELECT id FROM images WHERE url = ?), ?, ?, ?)`,
			d.Kind, d.ID, i, use.URL, use.Role, use.Alt, use.Caption); err != nil {
			return err
		}
	}
	return nil
}

// fillWords makes the search table again from the images and their uses. Even for thousands of
// images that is quick, and it cannot drift from them.
func fillWords(ctx context.Context, tx *sql.Tx) error {
	type row struct {
		id                 int64
		url, alts, caption string
	}
	var all []row
	err := each(ctx, tx, func(r *sql.Rows) error {
		var w row
		err := r.Scan(&w.id, &w.url, &w.alts, &w.caption)
		all = append(all, w)
		return err
	}, `SELECT i.id, i.url, coalesce(group_concat(u.alt, char(10)), ''), coalesce(group_concat(u.caption, char(10)), '')
		FROM images i LEFT JOIN uses u ON u.image = i.id GROUP BY i.id`)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM words`); err != nil {
		return err
	}
	for _, w := range all {
		if _, err := tx.ExecContext(ctx, `INSERT INTO words (rowid, name, alt, caption) VALUES (?, ?, ?, ?)`,
			w.id, library.FileName(w.url), w.alts, w.caption); err != nil {
			return err
		}
	}
	return nil
}

// Search lists the images that have every one of the words in their file name, alt texts and
// captions together, best match first. A word also finds longer words that start with it.
func (x *Index) Search(ctx context.Context, words string) ([]library.Image, error) {
	var terms []string
	for _, w := range strings.Fields(words) {
		if strings.ContainsFunc(w, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsNumber(r) }) {
			// In quotes nothing has a special meaning.
			terms = append(terms, `"`+strings.ReplaceAll(w, `"`, " ")+`"*`)
		}
	}
	if len(terms) == 0 {
		return nil, nil
	}
	var out []library.Image
	err := x.each(ctx, func(r *sql.Rows) error {
		var i library.Image
		err := r.Scan(&i.URL, &i.Original, &i.Uses, &i.Decorative)
		out = append(out, i)
		return err
	}, `SELECT i.url, i.original, (SELECT count(*) FROM uses u WHERE u.image = i.id), i.id IN (SELECT image FROM decorative)
		FROM words JOIN images i ON i.id = words.rowid WHERE words MATCH ? ORDER BY words.rank, i.url`, strings.Join(terms, " "))
	if err != nil {
		return nil, fmt.Errorf("search: %w", err)
	}
	return out, nil
}

// Coverage says how much of the site the index knows. Show it next to any count of uses.
func (x *Index) Coverage(ctx context.Context) (library.Coverage, error) {
	var c library.Coverage
	var at string
	err := x.db.QueryRowContext(ctx, `SELECT at, sees_everything,
		(SELECT count(*) FROM documents WHERE kind IN ('post', 'page')), (SELECT count(*) FROM documents WHERE unread <> '' AND kind IN ('post', 'page')),
		(SELECT coalesce(group_concat(title, ', '), '') FROM documents WHERE unread <> '' AND kind NOT IN ('post', 'page')),
		EXISTS (SELECT 1 FROM documents WHERE kind = 'site') FROM refresh`).
		Scan(&at, &c.SeesEverything, &c.Documents, &c.Unread, &c.NotRead, &c.BeyondPosts)
	if errors.Is(err, sql.ErrNoRows) {
		return library.Coverage{}, nil
	}
	if err == nil {
		c.RefreshedAt, err = time.Parse(time.RFC3339Nano, at)
	}
	if err != nil {
		return library.Coverage{}, fmt.Errorf("read coverage: %w", err)
	}
	return c, nil
}

// Images lists every known image by address, with the ones no longer used at 0.
func (x *Index) Images(ctx context.Context) ([]library.Image, error) {
	var out []library.Image
	err := x.each(ctx, func(r *sql.Rows) error {
		var i library.Image
		err := r.Scan(&i.URL, &i.Original, &i.Uses, &i.Decorative)
		out = append(out, i)
		return err
	}, `SELECT i.url, i.original, count(u.image), i.id IN (SELECT image FROM decorative) FROM images i LEFT JOIN uses u ON u.image = i.id GROUP BY i.id ORDER BY i.url`)
	if err != nil {
		return nil, fmt.Errorf("list images: %w", err)
	}
	return out, nil
}

// WhereUsed lists every use of the image at imageURL, by document title.
func (x *Index) WhereUsed(ctx context.Context, imageURL string) ([]library.Placement, error) {
	return x.placements(ctx, `WHERE i.url = ?`, imageURL)
}

// AllUses lists every use of every image, by document title and then in reading order.
func (x *Index) AllUses(ctx context.Context) ([]library.Placement, error) {
	return x.placements(ctx, ``)
}

// Documents lists every document with its images, by title. Ones without images are included.
func (x *Index) Documents(ctx context.Context) ([]library.Document, error) {
	uses, err := x.AllUses(ctx)
	if err != nil {
		return nil, err
	}
	images := map[library.Ref][]library.ImageUse{}
	for _, p := range uses {
		images[p.Document.Ref()] = append(images[p.Document.Ref()], p.Use)
	}
	var out []library.Document
	err = x.each(ctx, func(r *sql.Rows) error {
		var d library.Document
		var at string
		if err := r.Scan(&d.Kind, &d.ID, &d.Title, &d.URL, &d.Status, &at, &d.Unread); err != nil {
			return err
		}
		var err error
		d.UpdatedAt, err = time.Parse(time.RFC3339Nano, at)
		d.Images = images[d.Ref()]
		out = append(out, d)
		return err
	}, `SELECT kind, id, title, url, status, updated_at, unread FROM documents ORDER BY title, kind, id`)
	if err != nil {
		return nil, fmt.Errorf("list documents: %w", err)
	}
	return out, nil
}

func (x *Index) placements(ctx context.Context, where string, args ...any) ([]library.Placement, error) {
	var out []library.Placement
	err := x.each(ctx, func(r *sql.Rows) error {
		var p library.Placement
		var at string
		d, u := &p.Document, &p.Use
		if err := r.Scan(&d.Kind, &d.ID, &d.Title, &d.URL, &d.Status, &at, &d.Unread, &u.URL, &u.Role, &u.Alt, &u.Caption); err != nil {
			return err
		}
		var err error
		d.UpdatedAt, err = time.Parse(time.RFC3339Nano, at)
		out = append(out, p)
		return err
	}, `SELECT d.kind, d.id, d.title, d.url, d.status, d.updated_at, d.unread, i.url, u.role, u.alt, u.caption
		FROM images i JOIN uses u ON u.image = i.id JOIN documents d ON d.kind = u.kind AND d.id = u.document
		`+where+` ORDER BY d.title, d.kind, d.id, u.position`, args...)
	if err != nil {
		return nil, fmt.Errorf("find uses: %w", err)
	}
	return out, nil
}
