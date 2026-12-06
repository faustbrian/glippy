package rulecatalog_test

import (
	"path/filepath"
	"reflect"
	"testing"

	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

// errgroupFixture is a module that resolves golang.org/x/sync/errgroup to a
// local stand-in with the same API shape.
func errgroupFixture(files map[string]string) map[string]string {
	files["go.mod"] = "module example.com/annotated\n\ngo 1.25.0\n\n" +
		"require golang.org/x/sync v0.0.0\n\nreplace golang.org/x/sync => ./xsync\n"
	files["xsync/go.mod"] = "module golang.org/x/sync\n\ngo 1.25.0\n"
	files["xsync/errgroup/errgroup.go"] = `package errgroup

import "context"

type Group struct{}

func WithContext(ctx context.Context) (*Group, context.Context) { return &Group{}, ctx }

func (*Group) Go(func() error) {}

func (*Group) TryGo(func() error) bool { return true }

func (*Group) Wait() error { return nil }

func (*Group) SetLimit(int) {}
`
	return files
}

func TestErrgroupParentContextReportsParentUses(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"context"

	"golang.org/x/sync/errgroup"
)

func fetch(context.Context, int) error { return nil }

func run(ctx context.Context, ids []int) error {
	group, groupCtx := errgroup.WithContext(ctx)
	for _, id := range ids {
		group.Go(func() error {
			return fetch(ctx, id) //@ diag parent passed to a call
		})
	}
	group.TryGo(func() error {
		<-ctx.Done() //@ diag parent waited on
		return groupCtx.Err()
	})
	return group.Wait()
}

func nested(ctx context.Context) error {
	outer, outerCtx := errgroup.WithContext(ctx)
	outer.Go(func() error {
		inner, innerCtx := errgroup.WithContext(ctx) //@ diag parent of the outer group
		inner.Go(func() error {
			_ = innerCtx
			return fetch(ctx, 1) //@ diag reported once for both groups
		})
		return inner.Wait()
	})
	_ = outerCtx
	return outer.Wait()
}

func assigned(parent context.Context) error {
	var group *errgroup.Group
	var groupCtx context.Context
	group, groupCtx = errgroup.WithContext(parent)
	group.Go(func() error {
		_ = groupCtx
		return fetch((parent), 1) //@ diag assignment form
	})
	return group.Wait()
}
`
	got, want, messages := runAnnotatedRule(
		t,
		"errgroup-parent-context",
		errgroupFixture(map[string]string{"sample.go": input}),
	)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("errgroup-parent-context lines = %v, want %v (%v)", got, want, messages)
	}
	if message := messages["sample.go:15"];
		message !=
			"ctx is the parent of the group's context, so this function is not canceled when another of the group's functions fails | ctx" {
		t.Fatalf("errgroup-parent-context message = %q", message)
	}
}

func TestErrgroupParentContextIgnoresGroupContextAndOtherGroups(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"context"

	"golang.org/x/sync/errgroup"
)

func fetch(context.Context, int) error { return nil }

type lookalike struct{}

func (lookalike) Go(func() error) {}

func derived(ctx context.Context) error {
	group, groupCtx := errgroup.WithContext(ctx)
	group.Go(func() error { return fetch(groupCtx, 1) })
	_ = fetch(ctx, 2)
	return group.Wait()
}

func shadowed(ctx context.Context) error {
	group, groupCtx := errgroup.WithContext(ctx)
	group.Go(func() error {
		ctx := groupCtx
		return fetch(ctx, 1)
	})
	return group.Wait()
}

func discarded(ctx context.Context) error {
	group, _ := errgroup.WithContext(ctx)
	group.Go(func() error { return fetch(ctx, 1) })
	return group.Wait()
}

func plain(ctx context.Context) error {
	var group errgroup.Group
	group.Go(func() error { return fetch(ctx, 1) })
	return group.Wait()
}

func other(ctx context.Context) {
	group, groupCtx := errgroup.WithContext(ctx)
	_ = group
	var tasks lookalike
	tasks.Go(func() error { return fetch(ctx, 1) })
	worker := func() error { return fetch(ctx, 2) }
	group.Go(worker)
	_ = groupCtx
}

func cleanup(ctx context.Context) error {
	group, groupCtx := errgroup.WithContext(ctx)
	group.Go(func() error {
		<-groupCtx.Done()
		return fetch(ctx, 1)
	})
	return group.Wait()
}

func redeclared(ctx context.Context) error {
	group, ctx := errgroup.WithContext(ctx)
	group.Go(func() error { return fetch(ctx, 1) })
	return group.Wait()
}

func shadowedInBlock(ctx context.Context) error {
	{
		group, ctx := errgroup.WithContext(ctx)
		group.Go(func() error { return fetch(ctx, 1) })
		return group.Wait()
	}
}

func background(ctx context.Context) error {
	group, groupCtx := errgroup.WithContext(context.Background())
	group.Go(func() error { return fetch(groupCtx, 1) })
	_ = ctx
	return group.Wait()
}
`
	got, _, messages := runAnnotatedRule(
		t,
		"errgroup-parent-context",
		errgroupFixture(map[string]string{"sample.go": input}),
	)
	if len(got) != 0 {
		t.Fatalf("errgroup-parent-context near misses = %v (%v)", got, messages)
	}
}

func TestErrgroupParentContextScopesCleanupExemptions(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"context"
	"errors"
	"time"

	"golang.org/x/sync/errgroup"
)

type Job struct{}

func handle(context.Context, Job) error { return nil }

func release(context.Context, int) {}

func doneFirst(ctx context.Context, jobs <-chan Job) error {
	group, groupCtx := errgroup.WithContext(ctx)
	group.Go(func() error {
		for {
			select {
			case <-groupCtx.Done():
				release(ctx, 1)
				return nil
			case job := <-jobs:
				_ = handle(ctx, job) //@ diag job case after the done case
			}
		}
	})
	return group.Wait()
}

func jobFirst(ctx context.Context, jobs <-chan Job) error {
	group, groupCtx := errgroup.WithContext(ctx)
	group.Go(func() error {
		for {
			select {
			case job := <-jobs:
				_ = handle(ctx, job) //@ diag job case before the done case
			case <-groupCtx.Done():
				release(ctx, 1)
				return nil
			}
		}
	})
	return group.Wait()
}

func nestedGoroutine(ctx context.Context) error {
	group, groupCtx := errgroup.WithContext(ctx)
	group.Go(func() error {
		go func() {
			<-groupCtx.Done()
			release(ctx, 1)
		}()
		return handle(ctx, Job{}) //@ diag a nested goroutine's receive doesn't exempt the outer function
	})
	return group.Wait()
}

func deferred(ctx context.Context, lease int) error {
	group, groupCtx := errgroup.WithContext(ctx)
	group.Go(func() error {
		defer release(ctx, lease)
		defer func() { release(ctx, lease) }()
		return handle(groupCtx, Job{})
	})
	return group.Wait()
}

func detached(ctx context.Context) error {
	group, groupCtx := errgroup.WithContext(ctx)
	group.Go(func() error {
		_ = groupCtx
		return handle(context.WithoutCancel(ctx), Job{})
	})
	return group.Wait()
}

type traceKey struct{}

func derivedTimeout(ctx context.Context) error {
	group, groupCtx := errgroup.WithContext(ctx)
	group.Go(func() error {
		child, cancel := context.WithTimeout(groupCtx, time.Second)
		defer cancel()
		<-child.Done()
		release(ctx, 1)
		return nil
	})
	return group.Wait()
}

func derivedValue(ctx context.Context) error {
	group, groupCtx := errgroup.WithContext(ctx)
	group.Go(func() error {
		valued := context.WithValue(groupCtx, traceKey{}, 1)
		<-valued.Done()
		release(ctx, 1)
		return nil
	})
	return group.Wait()
}

func otherGroup(ctx context.Context) error {
	first, groupCtx := errgroup.WithContext(ctx)
	second, secondCtx := errgroup.WithContext(ctx)
	second.Go(func() error { return handle(secondCtx, Job{}) })
	first.Go(func() error {
		<-secondCtx.Done()
		release(ctx, 1) //@ diag another group's cancellation doesn't exempt this one
		return handle(groupCtx, Job{})
	})
	return errors.Join(first.Wait(), second.Wait())
}

func nestedGroups(ctx context.Context) error {
	outer, outerCtx := errgroup.WithContext(ctx)
	outer.Go(func() error {
		inner, innerCtx := errgroup.WithContext(outerCtx)
		inner.Go(func() error { return handle(innerCtx, Job{}) })
		<-innerCtx.Done()
		release(ctx, 1)
		return inner.Wait()
	})
	return outer.Wait()
}
`
	got, want, messages := runAnnotatedRule(
		t,
		"errgroup-parent-context",
		errgroupFixture(map[string]string{"sample.go": input}),
	)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("errgroup-parent-context lines = %v, want %v (%v)", got, want, messages)
	}
	root := t.TempDir()
	for name, content := range errgroupFixture(map[string]string{"sample.go": input}) {
		writeFixture(t, filepath.Join(root, name), content)
	}
	result := runOneRulePackages(t, root, "errgroup-parent-context")
	for _, file := range result.Files {
		for _, diagnostic := range file.Diagnostics {
			if diagnostic.Help !=
				"use groupCtx, the context errgroup.WithContext returned; for cleanup that must outlive the group's cancellation, use context.WithoutCancel(groupCtx)" {
				t.Fatalf("errgroup-parent-context help = %q", diagnostic.Help)
			}
		}
	}
}

func TestErrgroupParentContextMetadata(t *testing.T) {
	t.Parallel()

	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	rule, found := registry.Lookup("errgroup-parent-context")
	if !found {
		t.Fatal("errgroup-parent-context is not registered")
	}
	metadata := rule.Metadata()
	if metadata.Requirement != rules.RequireTypes ||
		!reflect.DeepEqual(metadata.Presets, []rules.Preset{rules.PresetSuspicious}) ||
		!reflect.DeepEqual(metadata.NodeInterests, []rules.NodeKind{rules.NodeFile}) ||
		metadata.DefaultSeverity != rules.SeverityWarn ||
		len(metadata.Examples) != 1 {
		t.Fatalf("errgroup-parent-context metadata = %#v", metadata)
	}
}
