// Package console serves the dashboard's Document Database screens under
// /console/v1/projects/{project}/documents (ADR-030): the data browser (collections, documents
// with their typed fields, create, edit, delete and recursive delete), the rules editor, the
// composite indexes, the single-field exemptions, the TTL policies and usage.
//
// The console API mounts these routes and authenticates them (ADR-010 S-4), with the CSRF header
// on writes (S-5). They act on the '(default)' database of a project the caller owns, as an
// admin the rules do not restrict, as the Firebase console does. Every operation goes through
// the service layer (package api) with the caller's account as an already authenticated admin
// (api.Call.Caller), so the values, names, limits, writes, queries and index administration are
// the ones the Firestore APIs serve, and their errors keep production's texts. Values travel in
// Firestore's REST form ({"stringValue": …}), so the dashboard shows and edits each type
// exactly. Every write is audited; the rules are saved and published by tenancy, which audits
// them itself. No route reads a body over 1 MiB.
//
// The routes live in one file per area: data.go, rules.go (with the Rules Playground,
// simulate.go), indexes.go; usage is here.
package console

import (
	"cmp"
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/arumadev/aruma/internal/platform/apierr"
	"github.com/arumadev/aruma/internal/platform/authn"
	"github.com/arumadev/aruma/internal/platform/consolemount"
	"github.com/arumadev/aruma/internal/platform/httpx"
	"github.com/arumadev/aruma/internal/platform/rules"
	"github.com/arumadev/aruma/internal/services/documents/api"
	"github.com/arumadev/aruma/internal/services/documents/core"
	"github.com/arumadev/aruma/internal/services/documents/value"
	"github.com/arumadev/aruma/internal/services/documents/wire"
	tcore "github.com/arumadev/aruma/internal/tenancy/core"
)

// Rules is the control plane's rulesets and releases, as the rules editor needs them; tenancy
// implements it.
type Rules interface {
	// CompileRules compiles a source under the configured limits, in a turn of the process's
	// compilations, as every compilation is (PublishRules's included).
	CompileRules(ctx context.Context, svc rules.Service, f rules.File) (*rules.Ruleset, rules.Issues, error)
	GetRuleset(ctx context.Context, p *authn.Principal, project, name string) (tcore.Ruleset, error)
	ListRulesets(ctx context.Context, p *authn.Principal, project string, opt tcore.ListOptions) (tcore.Page[tcore.Ruleset], error)
	GetRelease(ctx context.Context, p *authn.Principal, project, release string) (tcore.Release, error)
	// PublishRules saves a source and publishes it as release; ABORTED when replaces names
	// another ruleset than the published one.
	PublishRules(ctx context.Context, p *authn.Principal, project, release string, svc rules.Service, f rules.File, replaces *string) (tcore.Release, rules.Issues, error)
}

// Options configure the routes.
type Options struct {
	// Rules saves, reads and publishes the Firestore rules.
	Rules Rules
	// Audit records the dashboard's writes.
	Audit func(ctx context.Context, p *authn.Principal, project int64, action, target string, details map[string]any) error
}

// anyCred accepts the owner's session or a CLI token, like the console's other project routes.
var anyCred = authn.Policy{Session: true, AccessToken: true}

// maxBody is the body cap of every route here, the console's own (httpx.MaxBodyBytes, 1 MiB),
// enforced again by each route so it holds whatever mounts them. A document near the 1 MiB
// limit is larger than that in JSON: the dashboard cannot write one (ADR-030 §4).
const maxBody = httpx.MaxBodyBytes

// databaseID is the one database the dashboard shows.
const databaseID = "(default)"

// Routes returns the mount that registers the Document Database screens' routes with the console
// API. svc is nil while the Document Database is disabled: the routes still exist, the info
// route says so, and the others answer FAILED_PRECONDITION.
func Routes(svc *api.Service, opts Options) func(*consolemount.Mount) {
	return func(m *consolemount.Mount) {
		h := &handlers{svc: svc, opts: opts, m: m}
		h.handle("GET", base, h.getInfo)
		h.handle("GET", base+"/usage", h.getUsage)
		h.dataRoutes()
		h.rulesRoutes()
		h.indexRoutes()
	}
}

// base is the path every route here starts with.
const base = "/console/v1/projects/{project}/documents"

type handlers struct {
	svc  *api.Service
	opts Options
	m    *consolemount.Mount
}

// handle registers a route behind the console's authentication, with the body cap.
func (h *handlers) handle(method, pattern string, fn http.HandlerFunc) {
	h.m.Handle(anyCred, method, pattern, func(w http.ResponseWriter, r *http.Request) {
		if r.ContentLength > maxBody {
			h.m.Fail(w, r, apierr.PayloadTooLarge())
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, maxBody)
		fn(w, r)
	})
}

// errDisabled answers the routes of a server that does not serve the Document Database.
var errDisabled = apierr.New(apierr.FailedPrecondition, "The Document Database is not enabled on this server (documents.enabled).")

// target is what a request acts on: the project the caller owns, and who acts.
type target struct {
	project consolemount.ProjectRef
	caller  *authn.Principal
	// call is the caller as the service layer sees it: an admin, from the dashboard's account.
	call api.Call
}

// target resolves the {project} of the request for the signed-in owner. It fails, ready for
// Fail, when the project is not the caller's or the Document Database is disabled.
func (h *handlers) target(r *http.Request) (target, error) {
	p, err := h.m.Project(r)
	if err != nil {
		return target{}, err
	}
	if h.svc == nil {
		return target{}, errDisabled
	}
	caller := authn.FromContext(r.Context())
	if caller == nil || caller.Kind != authn.KindAccount {
		return target{}, apierr.New(apierr.PermissionDenied, "The dashboard's Document Database routes take an account's credentials.")
	}
	return target{project: p, caller: caller, call: api.Call{
		Transport: authn.TransportOf(r),
		Caller:    &authn.Caller{Role: authn.RoleAdmin, Principal: caller},
	}}, nil
}

// database is the database's name, projects/{p}/databases/(default).
func (t target) database() string { return "projects/" + t.project.ID + "/databases/" + databaseID }

// root is the name of the database's documents root.
func (t target) root() string { return t.database() + "/documents" }

// audit records a write that took effect. A log that cannot record it is the server's fault,
// and the caller learns of it: the change stands, and the message says so.
func (h *handlers) audit(r *http.Request, t target, action, name string, details map[string]any) error {
	if err := h.opts.Audit(context.WithoutCancel(r.Context()), t.caller, t.project.Number, action, name, details); err != nil {
		return apierr.Wrap(err, apierr.Internal, "The change was made, but the audit log did not record it.")
	}
	return nil
}

// docError renders the service layer's error as google.rpc.Status with its code and message,
// which are production's (the dashboard shows them as the Firebase console would).
func docError(err error) error {
	if e, ok := errors.AsType[*wire.Error](err); ok {
		if e.Code == wire.CodeInternal {
			return apierr.Wrap(err, apierr.Internal, "%s", e.Message)
		}
		return apierr.New(apierr.Code(e.Code), "%s", e.Message)
	}
	return err
}

func (h *handlers) fail(w http.ResponseWriter, r *http.Request, err error) {
	h.m.Fail(w, r, docError(err))
}

// Page sizes of the data browser. collectionsPage is the Firebase console's listCollectionIds
// pageSize (f7-production-console.md §2); defaultPage, a collection's documents, is a guess:
// the console reads them over Listen, without a page size that was recorded (ADR-030).
const (
	defaultPage     = 50
	collectionsPage = 300
	maxPage         = core.MaxPageSize
)

// getInfo describes the project's database: whether the server serves it, its name, and the
// limits the dashboard's reads and edits must respect.
func (h *handlers) getInfo(w http.ResponseWriter, r *http.Request) {
	p, err := h.m.Project(r)
	if err != nil {
		h.m.Fail(w, r, err)
		return
	}
	out := map[string]any{
		"enabled":    h.svc != nil,
		"databaseId": databaseID,
		"name":       "projects/" + p.ID + "/databases/" + databaseID,
	}
	if h.svc != nil {
		out["limits"] = map[string]any{
			"pageSize":            defaultPage,
			"collectionsPageSize": collectionsPage,
			"maxPageSize":         maxPage,
			"documentBytes":       value.MaxDocumentSize,
			"fieldDepth":          value.MaxDepth,
			"requestBytes":        maxBody,
			"recursiveDeleteDocs": maxRecursiveDelete,
		}
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}

// usagePeriods are the usage screen's periods, the Firebase console's (f7-production-console.md
// §5), by their query value. The counts are an hour a row, so a period starts at the start of
// its first hour: "60m" is the current hour and the one before.
var usagePeriods = map[string]time.Duration{
	"60m": time.Hour,
	"24h": 24 * time.Hour,
	"7d":  7 * 24 * time.Hour,
	"30d": 30 * 24 * time.Hour,
}

type usageJSON struct {
	Hour            string `json:"hour,omitempty"`
	Reads           int64  `json:"reads"`
	Writes          int64  `json:"writes"`
	Deletes         int64  `json:"deletes"`
	ListenersPeak   int64  `json:"listenersPeak"`
	ConnectionsPeak int64  `json:"connectionsPeak"`
	RulesAllows     int64  `json:"rulesAllows"`
	RulesDenies     int64  `json:"rulesDenies"`
	RulesErrors     int64  `json:"rulesErrors"`
}

// getUsage answers the project's usage over ?period= (60m, 24h, 7d or 30d; 24h when absent),
// as the Firebase console's usage tab shows it: the documents read, written and deleted, the
// peaks of snapshot listeners and active connections, and the rules' allows, denies and
// errors, in total and an hour a row. Totals sum the counts and keep the greatest peak. The
// counts are this project's alone (core.Usage).
func (h *handlers) getUsage(w http.ResponseWriter, r *http.Request) {
	t, err := h.target(r)
	if err != nil {
		h.m.Fail(w, r, err)
		return
	}
	period := cmp.Or(r.URL.Query().Get("period"), "24h")
	d, ok := usagePeriods[period]
	if !ok {
		h.m.Fail(w, r, apierr.Invalid("period", "period must be 60m, 24h, 7d or 30d."))
		return
	}
	now := time.Now()
	start := now.Add(-d).UTC().Truncate(time.Hour)
	hours, counted, err := h.svc.UsageHours(r.Context(), t.call, t.database(), start)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	if !counted {
		h.m.Fail(w, r, apierr.New(apierr.FailedPrecondition, "This server does not count the Document Database's usage."))
		return
	}
	var total usageJSON
	rows := make([]usageJSON, 0, len(hours))
	for _, u := range hours {
		rows = append(rows, usageJSON{Hour: rfc3339(u.Hour), Reads: u.Reads, Writes: u.Writes, Deletes: u.Deletes,
			ListenersPeak: u.ListenersPeak, ConnectionsPeak: u.ConnectionsPeak,
			RulesAllows: u.RulesAllows, RulesDenies: u.RulesDenies, RulesErrors: u.RulesErrors})
		total.Reads += u.Reads
		total.Writes += u.Writes
		total.Deletes += u.Deletes
		total.ListenersPeak = max(total.ListenersPeak, u.ListenersPeak)
		total.ConnectionsPeak = max(total.ConnectionsPeak, u.ConnectionsPeak)
		total.RulesAllows += u.RulesAllows
		total.RulesDenies += u.RulesDenies
		total.RulesErrors += u.RulesErrors
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"period": period, "start": rfc3339(start), "end": rfc3339(now), "granularity": "hour",
		"totals": total, "hours": rows,
	})
}
