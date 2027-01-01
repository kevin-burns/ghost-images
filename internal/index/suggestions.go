package index

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/kevin-burns/ghost-images/internal/suggest"
)

// Suggestions implements suggest.Store.
func (x *Index) Suggestions(ctx context.Context) ([]suggest.Suggestion, error) {
	var out []suggest.Suggestion
	err := x.each(ctx, func(r *sql.Rows) error {
		var s suggest.Suggestion
		var at string
		if err := r.Scan(&s.ID, &s.Document.Kind, &s.Document.ID, &s.Image, &s.Role, &s.Text, &s.By, &at, &s.State); err != nil {
			return err
		}
		var err error
		s.At, err = time.Parse(time.RFC3339Nano, at)
		out = append(out, s)
		return err
	}, `SELECT s.id, s.kind, s.document, i.url, s.role, s.text, s.made_by, s.at, s.state
		FROM suggestions s JOIN images i ON i.id = s.image ORDER BY s.id`)
	if err != nil {
		return nil, fmt.Errorf("list suggestions: %w", err)
	}
	return out, nil
}

// Suggest implements suggest.Store.
func (x *Index) Suggest(ctx context.Context, s suggest.Suggestion) error {
	_, err := x.db.ExecContext(ctx, `INSERT INTO suggestions (kind, document, image, role, text, made_by, at, state)
		VALUES (?, ?, (SELECT id FROM images WHERE url = ?), ?, ?, ?, ?, ?)`,
		s.Document.Kind, s.Document.ID, s.Image, s.Role, s.Text, s.By, stamp(s.At), s.State)
	if err != nil {
		return fmt.Errorf("keep suggestion: %w", err)
	}
	return nil
}

// Decide records the owner's decisions: the text, its author and the state of each suggestion.
// It records all of them or none.
func (x *Index) Decide(ctx context.Context, decisions []suggest.Suggestion) error {
	err := x.inTx(ctx, func(tx *sql.Tx) error {
		for _, s := range decisions {
			res, err := tx.ExecContext(ctx, `UPDATE suggestions SET text = ?, made_by = ?, state = ? WHERE id = ?`, s.Text, s.By, s.State, s.ID)
			if err != nil {
				return err
			}
			if n, err := res.RowsAffected(); err != nil || n != 1 {
				return errors.Join(err, fmt.Errorf("there is no suggestion %d", s.ID))
			}
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("record decision: %w", err)
	}
	return nil
}

// Setting returns a stored setting, or "" if there is none. Never store a key.
func (x *Index) Setting(ctx context.Context, name string) (string, error) {
	var value string
	err := x.db.QueryRowContext(ctx, `SELECT value FROM settings WHERE name = ?`, name).Scan(&value)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", fmt.Errorf("read setting: %w", err)
	}
	return value, nil
}

// SetSetting stores a setting.
func (x *Index) SetSetting(ctx context.Context, name, value string) error {
	if _, err := x.db.ExecContext(ctx, `INSERT OR REPLACE INTO settings VALUES (?, ?)`, name, value); err != nil {
		return fmt.Errorf("store setting: %w", err)
	}
	return nil
}
