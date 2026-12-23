package archtest

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// TestAuditActionsHaveLabels reads the actions the server can write to control.audit_log from the
// calls that record them, and checks the dashboard knows each: in AUDIT_ACTIONS, the filter's
// list, and with a label in both languages. An action that is not a string literal must come from
// one: a variable assigned literals in the same function, or a parameter whose callers in the
// package pass them.
func TestAuditActionsHaveLabels(t *testing.T) {
	recorded := map[string]string{} // action -> where it is recorded
	err := filepath.WalkDir("..", func(path string, d fs.DirEntry, err error) error {
		if err != nil || !d.IsDir() {
			return err
		}
		pkg := parsePackage(t, path)
		for _, fn := range pkg.funcs {
			// The functions that hand the action on: tenancy's Audit and each console's audit.
			if strings.EqualFold(fn.Name.Name, "audit") {
				continue
			}
			ast.Inspect(fn, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				i := pkg.actionArg(call)
				if i < 0 {
					return true
				}
				at := pkg.fset.Position(call.Pos()).String()
				actions := pkg.literals(call.Args[i], fn, 0)
				if len(actions) == 0 {
					t.Errorf("%s: cannot tell which action this records; pass a string literal", at)
				}
				for _, a := range actions {
					recorded[a] = at
				}
				return true
			})
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	// Guards the test itself: these come from a literal, a variable and a parameter.
	for _, a := range []string{"project.create", "apikey.disable", "documents.ttl.update", "storage.object.upload"} {
		if recorded[a] == "" {
			t.Errorf("%s was not found in the source; does this test still read the calls?", a)
		}
	}

	src, err := os.ReadFile("../../dashboard/src/features/audit/AuditScreen.tsx")
	if err != nil {
		t.Fatal(err)
	}
	list := regexp.MustCompile(`(?s)AUDIT_ACTIONS = \[(.*?)\]`).FindSubmatch(src)
	if list == nil {
		t.Fatal("AuditScreen.tsx has no AUDIT_ACTIONS")
	}
	known := map[string]bool{}
	for _, m := range regexp.MustCompile(`'([^']+)'`).FindAllSubmatch(list[1], -1) {
		known[string(m[1])] = true
	}
	labels := map[string]map[string]any{"en": auditLabels(t, "en"), "ar": auditLabels(t, "ar")}
	for _, a := range slices.Sorted(maps.Keys(recorded)) {
		if !known[a] {
			t.Errorf("%s: records %s, which AUDIT_ACTIONS (AuditScreen.tsx) does not list", recorded[a], a)
		}
		for lang, l := range labels {
			if label(l, a) == "" {
				t.Errorf("%s: records %s, which has no label in dashboard/messages/%s.json (audit.actions)", recorded[a], a, lang)
			}
		}
	}
	for a := range known {
		if recorded[a] == "" {
			t.Errorf("AUDIT_ACTIONS (AuditScreen.tsx) lists %s, which the server never records", a)
		}
	}
}

func auditLabels(t *testing.T, lang string) map[string]any {
	t.Helper()
	b, err := os.ReadFile("../../dashboard/messages/" + lang + ".json")
	if err != nil {
		t.Fatal(err)
	}
	var m struct {
		Audit struct {
			Actions map[string]any `json:"actions"`
		} `json:"audit"`
	}
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	return m.Audit.Actions
}

// label is the message at a dotted key of a nested catalog, or "".
func label(catalog map[string]any, key string) string {
	var at any = catalog
	for _, k := range strings.Split(key, ".") {
		m, _ := at.(map[string]any)
		at = m[k]
	}
	s, _ := at.(string)
	return s
}

// sourcePackage is one directory's non-test functions.
type sourcePackage struct {
	fset  *token.FileSet
	funcs []*ast.FuncDecl
}

func parsePackage(t *testing.T, dir string) sourcePackage {
	t.Helper()
	pkg := sourcePackage{fset: token.NewFileSet()}
	files, err := filepath.Glob(filepath.Join(dir, "*.go"))
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(pkg.fset, name, nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range f.Decls {
			if fn, ok := d.(*ast.FuncDecl); ok && fn.Body != nil {
				pkg.funcs = append(pkg.funcs, fn)
			}
		}
	}
	return pkg
}

// calleeName is the name a call calls, without its receiver or package.
func calleeName(call *ast.CallExpr) string {
	switch f := call.Fun.(type) {
	case *ast.Ident:
		return f.Name
	case *ast.SelectorExpr:
		return f.Sel.Name
	}
	return ""
}

// paramIndex is the position of a function's parameter, or -1.
func paramIndex(fn *ast.FuncDecl, name string) int {
	i := 0
	for _, f := range fn.Type.Params.List {
		for _, n := range f.Names {
			if n.Name == name {
				return i
			}
			i++
		}
	}
	return -1
}

// actionArg is the position of the action in a call that records one, or -1: the fourth argument
// of tenancy's Audit, and the action parameter of the package's own audit. Auth's own log
// (auth.audit), whose audit takes an event, is another table the dashboard does not show.
func (p sourcePackage) actionArg(call *ast.CallExpr) int {
	switch calleeName(call) {
	case "Audit":
		return 3
	case "audit":
		for _, fn := range p.funcs {
			if fn.Name.Name == "audit" {
				return paramIndex(fn, "action")
			}
		}
	}
	return -1
}

// literals returns every string an expression of fn may hold, following variables to their
// assignments and parameters to the package's calls; nil when one of them is not a literal.
func (p sourcePackage) literals(e ast.Expr, fn *ast.FuncDecl, depth int) []string {
	switch e := e.(type) {
	case *ast.BasicLit:
		if s, err := strconv.Unquote(e.Value); err == nil && e.Kind == token.STRING {
			return []string{s}
		}
	case *ast.Ident:
		if depth > 5 {
			return nil
		}
		var from []struct {
			e  ast.Expr
			fn *ast.FuncDecl
		}
		if i := paramIndex(fn, e.Name); i >= 0 {
			for _, caller := range p.funcs {
				ast.Inspect(caller, func(n ast.Node) bool {
					if call, ok := n.(*ast.CallExpr); ok && calleeName(call) == fn.Name.Name && len(call.Args) > i {
						from = append(from, struct {
							e  ast.Expr
							fn *ast.FuncDecl
						}{call.Args[i], caller})
					}
					return true
				})
			}
		}
		ast.Inspect(fn, func(n ast.Node) bool {
			if as, ok := n.(*ast.AssignStmt); ok && len(as.Lhs) == len(as.Rhs) {
				for i, l := range as.Lhs {
					if id, ok := l.(*ast.Ident); ok && id.Name == e.Name {
						from = append(from, struct {
							e  ast.Expr
							fn *ast.FuncDecl
						}{as.Rhs[i], fn})
					}
				}
			}
			return true
		})
		var out []string
		for _, f := range from {
			s := p.literals(f.e, f.fn, depth+1)
			if s == nil {
				return nil
			}
			out = append(out, s...)
		}
		return out
	}
	return nil
}
