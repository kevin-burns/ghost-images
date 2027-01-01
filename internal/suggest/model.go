package suggest

import (
	"cmp"
	"context"
	"errors"
)

// LocatedModel is a model that also says who receives what it is sent, or "" if that stays on
// this computer.
type LocatedModel interface {
	Model
	Where() string
}

// Settings keeps what the owner chose. It never holds a key.
type Settings interface {
	Setting(ctx context.Context, name string) (string, error)
	SetSetting(ctx context.Context, name, value string) error
}

// modelSetting is where the chosen model is kept.
const modelSetting = "model"

// RememberedModel returns the model that was used last, or "" if there is none.
func RememberedModel(ctx context.Context, s Settings) (string, error) {
	return s.Setting(ctx, modelSetting)
}

// ErrNoModel means that no model was given and none is remembered.
var ErrNoModel = errors.New("no model is chosen")

// Choice is the model to ask.
type Choice struct {
	// Name is provider/model, as the owner writes it.
	Name, Provider, Model string
}

// ChooseModel takes the given model, or else the remembered one.
func ChooseModel(ctx context.Context, s Settings, given string) (Choice, error) {
	stored, err := RememberedModel(ctx, s)
	if err != nil {
		return Choice{}, err
	}
	name := cmp.Or(given, stored)
	if name == "" {
		return Choice{}, ErrNoModel
	}
	provider, model, err := ParseModel(name)
	if err != nil {
		return Choice{}, err
	}
	return Choice{name, provider, model}, nil
}

// Remember keeps the choice for the next time. Call it once the model is known to work.
func (c Choice) Remember(ctx context.Context, s Settings) error {
	stored, err := RememberedModel(ctx, s)
	if err != nil || stored == c.Name {
		return err
	}
	return s.SetSetting(ctx, modelSetting, c.Name)
}
