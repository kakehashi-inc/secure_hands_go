package cli

import (
	"context"
	"errors"
	"net/http"

	"secure_hands/app/modules/client"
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

// remoteSettings is the answer of GET and PATCH /settings: the revision and
// the value of every setting.
type remoteSettings struct {
	Revision int64          `json:"revision"`
	Values   map[string]any `json:"values"`
}

// compatStatus returns the status that the settings s give.
func (s *remoteSettings) compatStatus() (services.CompatStatus, error) {
	enabled, ok := s.Values[settings.CompatEnabled].(bool)
	if !ok {
		return services.CompatStatus{}, errors.New("the server did not return the setting " + settings.CompatEnabled)
	}
	return services.CompatStatus{Enabled: enabled}, nil
}

// compatPatch is the body of PATCH /settings that saves compat.enabled; the
// pointer keeps false in a body that leaves out the zero fields.
type compatPatch struct {
	Enabled *bool            `json:"compat.enabled"`
	Reauth  *services.Reauth `json:"reauth,omitempty"`
}

func (b *RemoteBackend) CompatStatus(ctx context.Context) (services.CompatStatus, error) {
	var out remoteSettings
	if err := b.get(ctx, "/settings", nil, &out); err != nil {
		return services.CompatStatus{}, err
	}
	return out.compatStatus()
}

func (b *RemoteBackend) SetCompatEnabled(ctx context.Context, enabled bool) (services.CompatStatus, error) {
	in := compatPatch{Enabled: &enabled}
	var out remoteSettings
	_, err := b.critical(ctx, client.Request{Method: http.MethodPatch, Path: "/settings", Body: &in},
		func(r *services.Reauth) { in.Reauth = r }, &out)
	if err != nil {
		return services.CompatStatus{}, err
	}
	return out.compatStatus()
}
