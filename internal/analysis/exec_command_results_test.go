package analysis

import (
	"go/types"
	"testing"

	"golang.org/x/tools/go/packages"
)

const execCommandFixture = `package fixture

import "os/exec"

var stored = exec.Command("worker")

type Factory struct{}

func Build() *exec.Cmd { return exec.Command("worker") }
func (Factory) Build() *exec.Cmd { return exec.Command("worker") }
func Stored() *exec.Cmd { return stored }
func Paired() (*exec.Cmd, error) { return exec.Command("worker"), nil }
func External() *exec.Cmd
func Plain() {}
`

func TestExecCommandFactsIntersectPackageVariants(t *testing.T) {
	t.Parallel()

	fresh := returnStateTestPackage(t, execCommandFixture)
	// A package variant whose Build returns the stored command.
	changed := returnStateTestPackage(
		t,
		"package fixture\n\nimport \"os/exec\"\n\nvar stored = exec.Command(\"worker\")\n\n" +
			"func Build() *exec.Cmd { return stored }\n",
	)
	function := func(name string) *types.Func {
		object, _ := fresh.Types.Scope().Lookup(name).(*types.Func)
		return object
	}
	factory := fresh.Types.Scope().Lookup("Factory").Type()
	method, _, _ := types.LookupFieldOrMethod(factory, false, fresh.Types, "Build")
	facts := newNativeEffectFacts()
	facts.addExecCommandResults([]*packages.Package{nil, fresh})
	checkBuildVariantProbes(
		t,
		map[string][2]bool{
			"Build": {facts.NewExecCommandResult(function("Build")), true},
			"Factory.Build": {facts.NewExecCommandResult(method.(*types.Func)), true},
			"Stored": {facts.NewExecCommandResult(function("Stored")), false},
			"Paired": {facts.NewExecCommandResult(function("Paired")), false},
			"External": {facts.NewExecCommandResult(function("External")), false},
			"Plain": {facts.NewExecCommandResult(function("Plain")), false},
		},
	)

	cloned := cloneNativeEffectFacts(facts)
	if !cloned.NewExecCommandResult(function("Build")) || cloned.digest() != facts.digest() {
		t.Fatal("a cloned new-command fact changed")
	}
	cloned.execCommands["example.com/fixture.Other"] = struct{}{}
	if cloned.digest() == facts.digest() {
		t.Fatal("effect fact digest ignored a new-command fact")
	}

	for _, order := range [][]*packages.Package{{fresh, changed}, {changed, fresh}} {
		merged := newNativeEffectFacts()
		merged.addExecCommandResults(order)
		if merged.NewExecCommandResult(function("Build")) {
			t.Fatal("a new-command fact survived a disagreeing package variant")
		}
	}
	// A later layer that disproves a fact removes it, and no layer after
	// that adds it back, in these facts or a clone of them.
	facts.addExecCommandResults([]*packages.Package{changed})
	if facts.NewExecCommandResult(function("Build")) {
		t.Fatal("a disproved new-command fact was kept")
	}
	readded := cloneNativeEffectFacts(facts)
	facts.addExecCommandResults([]*packages.Package{fresh})
	readded.addExecCommandResults([]*packages.Package{fresh})
	if facts.NewExecCommandResult(function("Build")) ||
		readded.NewExecCommandResult(function("Build")) {
		t.Fatal("a later layer re-added a disproved new-command fact")
	}

	illTyped := returnStateTestPackage(t, execCommandFixture)
	illTyped.IllTyped = true
	skipped := newNativeEffectFacts()
	skipped.addExecCommandResults([]*packages.Package{illTyped})
	var missing *nativeEffectFacts
	if len(skipped.execCommands) != 0 ||
		missing.NewExecCommandResult(function("Build")) ||
		skipped.NewExecCommandResult(nil) {
		t.Fatal("an ill-typed package or incomplete query gave a new-command fact")
	}
}

func TestExecCommandFactsSkipBuildVariantSources(t *testing.T) {
	t.Parallel()

	runBuildVariantHelpers(
		t,
		"package fixture\n",
		"import \"os/exec\"\n",
		"func Build() *exec.Cmd { return exec.Command(\"worker\") }\n",
		func(
			t *testing.T,
			fixture buildVariantHelper,
			function func(string) *types.Func,
			package_ *packages.Package,
		) {
			facts := newNativeEffectFacts()
			facts.addExecCommandResults([]*packages.Package{package_})
			checkBuildVariantProbes(
				t,
				map[string][2]bool{
					"Build": {
						facts.NewExecCommandResult(function("Build")),
						!fixture.variant,
					},
				},
			)
		},
	)
}
