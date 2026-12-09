package analysis

import (
	"context"
	"go/types"
	"path/filepath"
	"testing"

	"github.com/faustbrian/glippy/internal/nilability"
	"github.com/faustbrian/glippy/internal/rules"
)

func TestNilabilityFactsBindTheEffectDigest(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writePurityInternalFile(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/project\n\ngo 1.26.0\n",
	)
	writePurityInternalFile(
		t,
		filepath.Join(root, "dep", "dep.go"),
		"package dep\n\ntype T struct{ F int }\n\nfunc Get() *T { return nil }\n\nfunc (T) Method() *T { return &T{} }\n\nfunc hidden() *T { return nil }\n",
	)
	writePurityInternalFile(
		t,
		filepath.Join(root, "user", "user.go"),
		"package user\n\nimport \"example.com/project/dep\"\n\nfunc Use() int { return dep.Get().F }\n",
	)
	options := PackageLoadOptions{
		Dir: root,
		Patterns: []string{"./user"},
		Requirement: rules.RequireSSA,
		LoadEffectFacts: true,
		LoadNilabilityFacts: true,
	}
	loaded, err := LoadPackages(context.Background(), options)
	if err != nil {
		t.Fatal(err)
	}
	facts := loaded.effectFacts
	dep := loaded.Packages[0].Imports["example.com/project/dep"]
	get := purityInternalFunction(dep, "Get")
	summary, found := facts.Nilability(get)
	if !found || summary.Results[0].State != nilability.ResultMayNil {
		t.Fatalf("dep.Get summary = %+v, %t", summary, found)
	}
	if _, found := cloneNativeEffectFacts(facts).Nilability(get); !found {
		t.Error("cloning lost a nilability fact")
	}
	before := facts.digest()
	identity, _ := nilabilityIdentity(get)
	changed, err := nilability.NewFact(
		nilability.Summary{Results: []nilability.Result{{State: nilability.ResultNonNil}}},
	)
	if err != nil {
		t.Fatal(err)
	}
	facts.nilability[identity] = changed
	if facts.digest() == before {
		t.Error("a changed summary kept the effect digest")
	}
	without := newNativeEffectFacts()
	if without.digest() == before {
		t.Error("nilability facts do not reach the effect digest")
	}
	var missing *nativeEffectFacts
	if _, found := missing.Nilability(get); found {
		t.Error("missing facts reported a summary")
	}
}

func TestNilabilityVariantsJoin(t *testing.T) {
	t.Parallel()

	facts := newNativeEffectFacts()
	pkg := types.NewPackage("example.com/project/dep", "dep")
	signature := types.NewSignatureType(
		nil,
		nil,
		nil,
		nil,
		types.NewTuple(types.NewParam(0, pkg, "", types.NewPointer(types.Typ[types.Int]))),
		false,
	)
	function := types.NewFunc(0, pkg, "Get", signature)
	pkg.Scope().Insert(function)
	nonNil, _ := nilability.NewFact(
		nilability.Summary{Results: []nilability.Result{{State: nilability.ResultNonNil}}},
	)
	mayNil, _ := nilability.NewFact(
		nilability.Summary{
			Results: []nilability.Result{
				{
					State: nilability.ResultMayNil,
					Reason: nilability.ReturnsNilLiteral,
				},
			},
		},
	)
	if err := facts.addNilability(function, nonNil); err != nil {
		t.Fatal(err)
	}
	if err := facts.addNilability(function, mayNil); err != nil {
		t.Fatal(err)
	}
	summary, _ := facts.Nilability(function)
	if summary.Results[0].State != nilability.ResultMayNil ||
		summary.Results[0].Reason != nilability.ReturnsNilLiteral {
		t.Errorf("joined variants = %+v", summary.Results[0])
	}
}
