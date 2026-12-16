package cli

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"strconv"

	"secure_hands/app/modules/services"
	"secure_hands/app/modules/settings"
)

// compatBackend is the part of a Backend that switches the forwarding of
// imported links.
type compatBackend interface {
	// CompatStatus returns whether the imported links are forwarded; the
	// local mode also returns the numbers of the links.
	CompatStatus(ctx context.Context) (services.CompatStatus, error)
	// SetCompatEnabled saves the setting compat.enabled as enabled and
	// returns the status.
	SetCompatEnabled(ctx context.Context, enabled bool) (services.CompatStatus, error)
}

func (b *LocalBackend) CompatStatus(ctx context.Context) (services.CompatStatus, error) {
	return services.NewCompat(b.users).Status(ctx, b.actor)
}

func (b *LocalBackend) SetCompatEnabled(ctx context.Context, enabled bool) (services.CompatStatus, error) {
	out, changed, err := services.NewCompat(b.users).SetEnabled(ctx, b.actor, enabled)
	if changed {
		b.changed = true
	}
	return out, err
}

// CompatLinks returns the imported links of kind ("" for both kinds).
func (b *LocalBackend) CompatLinks(ctx context.Context, kind string) (services.CompatLinks, error) {
	return services.NewCompat(b.users).Links(ctx, b.actor, kind)
}

// compatStatus returns the status that the settings s of the remote mode
// give, whose values are JSON texts.
func compatStatus(s services.SettingsValues) (services.CompatStatus, error) {
	var enabled bool
	raw, ok := s.Values[settings.CompatEnabled].(jsontext.Value)
	if !ok || json.Unmarshal(raw, &enabled) != nil {
		return services.CompatStatus{}, errors.New("the server did not return the setting " + settings.CompatEnabled)
	}
	return services.CompatStatus{Enabled: enabled}, nil
}

func (b *RemoteBackend) CompatStatus(ctx context.Context) (services.CompatStatus, error) {
	s, err := b.GetSettings(ctx)
	if err != nil {
		return services.CompatStatus{}, err
	}
	return compatStatus(s)
}

func (b *RemoteBackend) SetCompatEnabled(ctx context.Context, enabled bool) (services.CompatStatus, error) {
	in := services.SettingsPatch{Values: []services.SettingInput{
		{Key: settings.CompatEnabled, Value: jsontext.Value(strconv.FormatBool(enabled))},
	}}
	s, err := b.UpdateSettings(ctx, in, false, "")
	if err != nil {
		return services.CompatStatus{}, err
	}
	return compatStatus(s)
}
