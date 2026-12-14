package analysis_test

import (
	"context"
	"go/ast"
	"path/filepath"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rules"
)

// TestRunControlFlowSummarizesReceiverCopiesByTheirUse covers receiver-copy
// calls inside parameter and receiver summaries. A copy used inline,
// discarded, formatted or lent to a borrowing callee leaves the value
// borrowed; a copy that is closed, returned, handed to an owning callee or
// used in a way the summary does not recognize hands the value off. The
// run summarizes every loaded package together, so the copy methods of
// both the imported package and this one are judged from their source.
func TestRunControlFlowSummarizesReceiverCopiesByTheirUse(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeTypesFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/project\n\ngo 1.26.0\n",
	)
	writeTypesFixture(
		t,
		filepath.Join(root, "client", "client.go"),
		`package client

type pool struct{}

func (*pool) Close() error { return nil }

type Client struct {
	pool *pool
	name string
	Hook func() error
}

func (c *Client) Close() error { return c.pool.Close() }

func (c *Client) Ping() error { return nil }

func (c *Client) Lend(other *Client) error { return other.Ping() }

func (c *Client) WithName(name string) *Client {
	peer := *c
	peer.name = name
	return &peer
}

func (c *Client) WithClosed(name string, other *Client) *Client {
	_ = other.Close()
	peer := *c
	peer.name = name
	return &peer
}
`,
	)
	writeTypesFixture(
		t,
		filepath.Join(root, "project.go"),
		`package project

import (
	"fmt"

	"example.com/project/client"
)

type Local struct {
	client *client.Client
	name string
}

func (l *Local) Close() error { return l.client.Close() }

func (l *Local) Ping() error { return nil }

func (l *Local) WithName(name string) *Local {
	peer := *l
	peer.name = name
	return &peer
}

func (l *Local) PingNamed() error { return l.WithName("x").Ping() }

func (l *Local) CloseNamed() error { return l.WithName("x").Close() }

func ping(c *client.Client) error { return c.WithName("x").Ping() }

func pingLocal(l *Local) error { return l.WithName("x").Ping() }

func pingChained(c *client.Client) error { return c.WithName("a").WithName("b").Ping() }

func borrow(c *client.Client) error { return c.Ping() }

func lendNamed(c *client.Client) error { return borrow(c.WithName("x")) }

func printNamed(c *client.Client) { fmt.Println(c.WithName("x")) }

func discardNamed(c *client.Client) { _ = c.WithName("x") }

func dropNamed(c *client.Client) { c.WithName("x") }

func closeNamed(c *client.Client) error { return c.WithName("x").Close() }

func named(c *client.Client) *client.Client { return c.WithName("x") }

func own(c *client.Client) error { return c.Close() }

func ownNamed(c *client.Client) error { return own(c.WithName("x")) }

func bindNamed(c *client.Client) error {
	copied := c.WithName("x")
	return copied.Ping()
}

var dynamic func(*client.Client)

func dynamicNamed(c *client.Client) { dynamic(c.WithName("x")) }

func hookNamed(c *client.Client) error { return c.WithName("x").Hook() }

func closeThroughCopy(c *client.Client) error { return c.WithClosed("x", c).Ping() }

func expressionNamed(c *client.Client) error {
	return (*client.Client).Lend(c.WithName("x"), nil)
}

func switchNamed(c *client.Client) int {
	switch c.WithName("x") {
	case nil:
		return 0
	}
	return 1
}

func inspect(c *client.Client, l *Local) {
	ping(c)
	pingLocal(l)
	pingChained(c)
	lendNamed(c)
	printNamed(c)
	discardNamed(c)
	dropNamed(c)
	closeNamed(c)
	named(c)
	ownNamed(c)
	bindNamed(c)
	dynamicNamed(c)
	hookNamed(c)
	closeThroughCopy(c)
	switchNamed(c)
	expressionNamed(c)
	l.PingNamed()
	l.CloseNamed()
}
`,
	)
	loaded, err := analysis.LoadPackages(
		context.Background(),
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"./..."},
			Requirement: rules.RequireControlFlow,
			LoadEffectFacts: true,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	summaries := make(map[string]rules.ParameterEffectSummary)
	metadata := controlFlowMetadata("receiver-copy-effects")
	metadata.RequiresEffectFacts = true
	rule := controlFlowRule{
		metadata: metadata,
		run: func(ctx *rules.ControlFlowContext) ([]rules.Finding, error) {
			declaration, ok := ctx.Function().(*ast.FuncDecl)
			if !ok || declaration.Name.Name != "inspect" {
				return nil, nil
			}
			for _, statement := range declaration.Body.List {
				call := statement.(*ast.ExprStmt).X.(*ast.CallExpr)
				switch function := call.Fun.(type) {
				case *ast.Ident:
					summaries[function.Name] = ctx.ParameterEffect(call, 0)
				case *ast.SelectorExpr:
					summaries[function.Sel.Name] = ctx.ReceiverEffect(call)
				}
			}
			return nil, nil
		},
	}
	registry, err := rules.NewRegistry(rule)
	if err != nil {
		t.Fatal(err)
	}
	selection, err := registry.Resolve(rules.PresetCorrectness, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := analysis.RunControlFlow(context.Background(), loaded, registry, selection);
		err != nil {
		t.Fatal(err)
	}
	// An untaken copy still applies the summaries of the call's arguments.
	if summary := summaries["closeThroughCopy"];
		!summary.GuaranteesAny(rules.ParameterEffectClose) {
		t.Errorf("closeThroughCopy summary = %#v, want a close", summary)
	}
	for _, name := range
		[]string{
			"ping",
			"pingLocal",
			"pingChained",
			"lendNamed",
			"printNamed",
			"discardNamed",
			"dropNamed",
			"PingNamed",
		} {
		if summary := summaries[name]; !summary.Known || summary.Kinds != 0 {
			t.Errorf("%s summary = %#v, want a borrow", name, summary)
		}
	}
	for _, name := range
		[]string{
			"closeNamed",
			"named",
			"ownNamed",
			"bindNamed",
			"dynamicNamed",
			"hookNamed",
			"switchNamed",
			"expressionNamed",
			"CloseNamed",
		} {
		if summary := summaries[name];
			!summary.GuaranteesAny(rules.ParameterEffectTransfer) {
			t.Errorf("%s summary = %#v, want a hand-off", name, summary)
		}
	}
}
