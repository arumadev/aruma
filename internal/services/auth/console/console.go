// Package console serves the dashboard's project Auth screens under
// /console/v1/projects/{project}/auth. The console API mounts these routes and authenticates
// them; they act through the Auth service on a project the caller owns. The routes live in one
// file per area: users.go, email.go, providers.go.
package console

import (
	"context"
	"errors"
	"net/http"
	"reflect"
	"slices"
	"strings"

	"github.com/arumadev/aruma/internal/platform/apierr"
	"github.com/arumadev/aruma/internal/platform/authn"
	"github.com/arumadev/aruma/internal/platform/consolemount"
	"github.com/arumadev/aruma/internal/services/auth/api"
	"github.com/arumadev/aruma/internal/services/auth/core"
)

// anyCred accepts the owner's session or a CLI token, like the console's other project routes.
var anyCred = authn.Policy{Session: true, AccessToken: true}

// Options configure the routes.
type Options struct {
	// Limits are the Auth API's, shown read-only.
	Limits api.Limits
	// Audit records the changes made here in the project's audit log.
	Audit func(ctx context.Context, p *authn.Principal, project int64, action, target string, details map[string]any) error
}

// Routes returns the mount that registers the Auth screens' routes with the console API. Every
// change they make is recorded in the project's audit log.
func Routes(svc *core.Service, opts Options) func(*consolemount.Mount) {
	return func(m *consolemount.Mount) {
		h := &handlers{svc: svc, m: m, opts: opts}
		h.authRoutes()
		h.authEmailRoutes()
		h.authProviderRoutes()
	}
}

type handlers struct {
	svc  *core.Service
	m    *consolemount.Mount
	opts Options
}

// audit records a change that took effect: what was changed (a uid, a setting's name), never the
// values, which include passwords, secrets and claims. When the log cannot record it, the change
// stands and the caller learns of it.
func (h *handlers) audit(r *http.Request, p core.Project, action, target string, details map[string]any) error {
	ctx := context.WithoutCancel(r.Context())
	if err := h.opts.Audit(ctx, authn.FromContext(ctx), p.Number, action, target, details); err != nil {
		return apierr.Wrap(err, apierr.Internal, "The change was made, but the audit log did not record it.")
	}
	return nil
}

// fieldsSet returns the JSON names of the optional fields a request body set, except those in
// skip. in is the body: a struct whose optional fields are pointers.
func fieldsSet(in any, skip ...string) []string {
	out := []string{}
	v := reflect.ValueOf(in)
	for i := range v.NumField() {
		name, _, _ := strings.Cut(v.Type().Field(i).Tag.Get("json"), ",")
		if f := v.Field(i); f.Kind() == reflect.Pointer && !f.IsNil() && !slices.Contains(skip, name) {
			out = append(out, name)
		}
	}
	return out
}

// project resolves the {project} of the request for the signed-in owner.
func (h *handlers) project(r *http.Request) (core.Project, error) {
	p, err := h.m.Project(r)
	if err != nil {
		return core.Project{}, err
	}
	return core.Project{Number: p.Number, ID: p.ID}, nil
}

// authError renders Auth errors as google.rpc.Status, like the rest of the console API. The
// Identity Toolkit code stays in the message so the dashboard can map it.
func authError(err error) error {
	var e *core.Error
	if !errors.As(err, &e) {
		return err
	}
	code := apierr.InvalidArgument
	switch e.Code {
	case core.ErrUserNotFound.Code:
		code = apierr.NotFound
	case core.ErrEmailExists.Code, core.ErrUIDExists.Code:
		code = apierr.AlreadyExists
	}
	return apierr.New(code, "%s", e.Error())
}

func (h *handlers) failAuth(w http.ResponseWriter, r *http.Request, err error) {
	h.m.Fail(w, r, authError(err))
}
