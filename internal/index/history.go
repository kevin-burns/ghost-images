package index

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/kevin-burns/ghost-images/internal/change"
)

// Begin implements change.History.
func (x *Index) Begin(ctx context.Context, r change.Record, copied []byte) (int64, error) {
	var id int64
	err := x.inTx(ctx, func(tx *sql.Tx) error {
		if len(copied) == 0 {
			return errors.New("there is no copy to keep")
		}
		d := r.Document
		res, err := tx.ExecContext(ctx, `INSERT INTO records (kind, document, title, url, status, at, state, undoes, cards, places)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, d.Kind, d.ID, d.Title, d.URL, d.Status, stamp(r.At), r.State, r.Undoes, r.Cards, r.Places)
		if err != nil {
			return err
		}
		if id, err = res.LastInsertId(); err != nil {
			return err
		}
		for i, e := range r.Edits {
			if _, err := tx.ExecContext(ctx, `INSERT INTO record_edits VALUES (?, ?, ?, ?, ?, ?)`, id, i, e.Image, e.Role, e.Old, e.New); err != nil {
				return err
			}
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO record_copies VALUES (?, ?)`, id, copied)
		return err
	})
	if err != nil {
		return 0, fmt.Errorf("record write: %w", err)
	}
	return id, nil
}

// Finish implements change.History.
func (x *Index) Finish(ctx context.Context, id int64, s change.State) error {
	res, err := x.db.ExecContext(ctx, `UPDATE records SET state = ? WHERE id = ?`, s, id)
	if err != nil {
		return fmt.Errorf("record outcome: %w", err)
	}
	if n, err := res.RowsAffected(); err != nil || n != 1 {
		return errors.Join(err, fmt.Errorf("there is no write %d", id))
	}
	return nil
}

// Records implements change.History.
func (x *Index) Records(ctx context.Context) ([]change.Record, error) {
	var out []change.Record
	// One query, so that a write at the same time cannot be half seen.
	err := x.each(ctx, func(r *sql.Rows) error {
		var rec change.Record
		var e change.Edit
		var at string
		d := &rec.Document
		if err := r.Scan(&rec.ID, &d.Kind, &d.ID, &d.Title, &d.URL, &d.Status, &at, &rec.State, &rec.Undoes, &rec.Cards, &rec.Places, &e.Image, &e.Role, &e.Old, &e.New); err != nil {
			return err
		}
		if len(out) == 0 || out[len(out)-1].ID != rec.ID {
			var err error
			if rec.At, err = time.Parse(time.RFC3339Nano, at); err != nil {
				return err
			}
			out = append(out, rec)
		}
		last := &out[len(out)-1]
		last.Edits = append(last.Edits, e)
		return nil
	}, `SELECT r.id, r.kind, r.document, r.title, r.url, r.status, r.at, r.state, r.undoes, r.cards, r.places, e.image, e.role, e.old, e.new
		FROM records r JOIN record_edits e ON e.record = r.id ORDER BY r.id, e.position`)
	if err != nil {
		return nil, fmt.Errorf("list writes: %w", err)
	}
	return out, nil
}

// Copy implements change.History.
func (x *Index) Copy(ctx context.Context, id int64) ([]byte, error) {
	var out []byte
	err := x.db.QueryRowContext(ctx, `SELECT copy FROM record_copies WHERE record = ?`, id).Scan(&out)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("there is no write %d", id)
	}
	if err != nil {
		return nil, fmt.Errorf("read copy: %w", err)
	}
	return out, nil
}
