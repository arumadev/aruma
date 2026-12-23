package core

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/arumadev/aruma/internal/platform/rules"
)

// The rules decide on the object an upload replaces, not on the one they saw before the commit:
// of two uploads of a new name under "allow create: if resource == null", the second to commit is
// refused, and an object deleted in between is decided on as missing.
func TestRulesDecideOnTheObjectReplaced(t *testing.T) {
	ctx := context.Background()
	user := Principal{Kind: PrincipalAnonymous}
	upload := map[string]func(e *env, name string) error{
		"insert": func(e *env, name string) error {
			_, err := e.s.Insert(ctx, e.a, user, UploadSpec{Name: name, Surface: SurfaceFirebase, Declared: -1}, strings.NewReader("mine"), 4)
			return err
		},
		"session": func(e *env, name string) error {
			id, err := e.s.StartUpload(ctx, e.a, user, UploadSpec{Name: name, Surface: SurfaceFirebase, Declared: 4})
			if err != nil {
				return err
			}
			_, err = e.s.WriteUpload(ctx, e.a, name, id, nil, Chunk{Body: strings.NewReader("mine"), Length: 4, Total: -1, Finalize: true})
			return err
		},
	}
	for how, up := range upload {
		t.Run(how, func(t *testing.T) {
			e := newEnv(t)
			// decide allows as the rule says, and lets race run once right after the first decision.
			decide := func(allowed func(*Object) bool, race func()) {
				asked := 0
				e.s.authorizeHook = func(_ context.Context, _ Bucket, p Principal, op ruleOp) error {
					if p.Kind == PrincipalAdmin || op.Method != rules.MethodCreate {
						return nil
					}
					if !allowed(op.Resource) {
						return ErrPermissionDenied
					}
					if asked++; asked == 1 {
						race()
					}
					return nil
				}
			}

			decide(func(o *Object) bool { return o == nil }, func() { e.insert(e.a, "new.txt", "theirs") })
			if err := up(e, "new.txt"); !errors.Is(err, ErrPermissionDenied) {
				t.Errorf("a create that became an overwrite = %v, want ErrPermissionDenied", err)
			}
			if got := e.read(e.a, "new.txt"); got != "theirs" {
				t.Errorf("the object holds %q", got)
			}

			e.insert(e.a, "old.txt", "old")
			decide(func(o *Object) bool { return o != nil }, func() {
				if err := e.s.Delete(ctx, e.a, "old.txt", asAdmin(), SurfaceGCS, Preconditions{}); err != nil {
					t.Fatal(err)
				}
			})
			if err := up(e, "old.txt"); !errors.Is(err, ErrPermissionDenied) {
				t.Errorf("an overwrite that became a create = %v, want ErrPermissionDenied", err)
			}

			// Allowed either way, a race only means the last write stands.
			decide(func(*Object) bool { return true }, func() { e.insert(e.a, "any.txt", "theirs") })
			if err := up(e, "any.txt"); err != nil {
				t.Error(err)
			}
			if got := e.read(e.a, "any.txt"); got != "mine" {
				t.Errorf("the object holds %q", got)
			}
			e.checkUsage(projectA)
		})
	}
}
