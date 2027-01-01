package suggest

import (
	"context"
	"errors"
	"testing"
)

type settings struct {
	values map[string]string
	writes int
}

func (s *settings) Setting(_ context.Context, name string) (string, error) {
	return s.values[name], nil
}

func (s *settings) SetSetting(_ context.Context, name, value string) error {
	s.values[name] = value
	s.writes++
	return nil
}

func TestChooseModel(t *testing.T) {
	ctx := t.Context()
	s := &settings{values: map[string]string{}}
	if _, err := ChooseModel(ctx, s, ""); !errors.Is(err, ErrNoModel) {
		t.Errorf("with nothing to choose from: %v", err)
	}
	if _, err := ChooseModel(ctx, s, "gemma"); !errors.Is(err, ErrModel) {
		t.Errorf("without a provider: %v", err)
	}

	c, err := ChooseModel(ctx, s, "ollama/x/y:1")
	if err != nil || c.Name != "ollama/x/y:1" || c.Provider != "ollama" || c.Model != "x/y:1" || s.writes != 0 {
		t.Fatalf("got %+v, %v after %d writes", c, err, s.writes)
	}
	if err := c.Remember(ctx, s); err != nil {
		t.Fatal(err)
	}

	c, err = ChooseModel(ctx, s, "")
	if err != nil || c.Name != "ollama/x/y:1" {
		t.Fatalf("the remembered one: %+v, %v", c, err)
	}
	if err := c.Remember(ctx, s); err != nil || s.writes != 1 {
		t.Errorf("remembering it again wrote %d times, %v", s.writes, err)
	}
	if name, err := RememberedModel(ctx, s); name != "ollama/x/y:1" || err != nil {
		t.Errorf("got %q, %v", name, err)
	}
}
