package analysis

import (
	"context"
	"go/types"
	"os"
	"testing"

	"golang.org/x/tools/go/cfg"
	"golang.org/x/tools/go/packages"

	"github.com/faustbrian/glippy/internal/rules"
)

// TestParameterEffectsReadReceiverCopiesOnlyWhereCallersReadFacts covers a
// copy method declared in a build variant. An exported one may differ in
// another variant, so no caller reads it as a copy and its unknown receiver
// summary decides, while an unexported one referenced only from its own
// file holds for those callers.
func TestParameterEffectsReadReceiverCopiesOnlyWhereCallersReadFacts(t *testing.T) {
	t.Parallel()

	runBuildVariantHelpers(
		t,
		"package fixture\ntype Client struct{ name string }\n" +
			"func (*Client) Ping() error { return nil }\n" +
			"func (c *Client) PingNamed() error { return c.WithName(\"x\").Ping() }\n",
		"",
		"func (c *Client) WithName(name string) *Client {\n" +
			"\tpeer := *c\n\tpeer.name = name\n\treturn &peer\n}\n" +
			"func (c *Client) withName(name string) *Client {\n" +
			"\tpeer := *c\n\tpeer.name = name\n\treturn &peer\n}\n" +
			"func useLocal(c *Client) error { return c.withName(\"x\").Ping() }\n",
		checkReceiverCopyVariants,
	)
}

func checkReceiverCopyVariants(
	t *testing.T,
	fixture buildVariantHelper,
	function func(string) *types.Func,
	package_ *packages.Package,
) {
	packages_ := []*packages.Package{package_}
	noReturns := newNoReturnAnalysis(context.Background(), packages_, nil)
	effects := newNativeEffectFacts()
	analysis := newParameterEffectAnalysis(context.Background(), packages_, effects, noReturns)
	client := types.NewPointer(package_.Types.Scope().Lookup("Client").Type())
	object, _, _ := types.LookupFieldOrMethod(client, true, package_.Types, "PingNamed")
	method := analysis.receiverSummary(object.(*types.Func))
	local := analysis.summary(function("useLocal"), 0)
	checkBuildVariantProbes(
		t,
		map[string][2]bool{
			"PingNamed borrows": {method.Known && method.Kinds == 0, !fixture.variant},
			"useLocal borrows": {local.Known && local.Kinds == 0, true},
		},
	)
}

// TestParameterEffectsReadReceiverCopiesFromEarlierLayers covers a copy
// method of an imported package, which a later effect layer reads from
// its recorded fact.
func TestParameterEffectsReadReceiverCopiesFromEarlierLayers(t *testing.T) {
	t.Parallel()

	root := writeBuildVariantModule(
		t,
		map[string]string{
			"go.mod": "module example.com/project\n\ngo 1.26.0\n",
			"client/client.go": `package client

type Client struct{ name string }

func (c *Client) Ping() error { return nil }

func (c *Client) WithName(name string) *Client {
	peer := *c
	peer.name = name
	return &peer
}
`,
			"project.go": `package project

import "example.com/project/client"

func Ping(c *client.Client) error { return c.WithName("x").Ping() }
`,
		},
	)
	loaded, err := LoadPackages(
		context.Background(),
		PackageLoadOptions{
			Dir: root,
			Patterns: []string{"./..."},
			Requirement: rules.RequireControlFlow,
			LoadEffectFacts: true,
			Env: append(os.Environ(), "CGO_ENABLED=0", "GOENV=off"),
			rootEffectLayer: true,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	var ping *types.Func
	for _, pkg := range loaded.Packages {
		if pkg.PkgPath == "example.com/project" {
			ping = pkg.Types.Scope().Lookup("Ping").(*types.Func)
		}
	}
	if summary := loaded.effectFacts.ParameterEffect(ping, 0);
		!loaded.rootEffects || !summary.Known || summary.Kinds != 0 {
		t.Fatalf("Ping summary = %#v, want a borrow from a layered fact", summary)
	}
}

// TestSummarizeParameterNeedsAGraphAndAVariable covers walks that have
// nothing to walk, which prove nothing.
func TestSummarizeParameterNeedsAGraphAndAVariable(t *testing.T) {
	t.Parallel()

	analysis := &parameterEffectAnalysis{ctx: context.Background()}
	variable := types.NewVar(0, nil, "value", types.Typ[types.Int])
	graph := &cfg.CFG{Blocks: []*cfg.Block{{Live: true}}}
	for name, summary := range
		map[string]rules.ParameterEffectSummary{
			"no graph": analysis.summarizeParameter(
				nil,
				&types.Info{},
				variable,
				false,
			),
			"no blocks": analysis.summarizeParameter(
				&cfg.CFG{},
				&types.Info{},
				variable,
				false,
			),
			"no info": analysis.summarizeParameter(graph, nil, variable, false),
			"no variable": analysis.summarizeParameter(
				graph,
				&types.Info{},
				nil,
				false,
			),
		} {
		if summary.Known {
			t.Errorf("%s summary = %#v, want unknown", name, summary)
		}
	}
}
