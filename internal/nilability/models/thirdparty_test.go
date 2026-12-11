package models

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// assertionConditions gives the condition each modeled testify assertion
// checks, as its documentation states.
var assertionConditions = map[string]string{
	"Nil": "nil",
	"NotNil": "non-nil",
	"NotEmpty": "non-empty",
	"NoError": "nil",
	"Error": "non-nil",
	"EqualError": "non-nil",
	"ErrorContains": "non-nil",
	"True": "true",
	"False": "false",
}

// comparisonConditions gives the compared condition each modeled testify
// comparison checks, with its parameter and the other parameter it relates
// to in the package function's signature.
var comparisonConditions = map[string]struct {
	state string
	param, other int
}{
	"Equal": {"equal", 1, 2},
	"NotEqual": {"not-equal", 1, 2},
	"Greater": {"greater", 1, 2},
	"GreaterOrEqual": {"at-least", 1, 2},
	"Less": {"greater", 2, 1},
	"LessOrEqual": {"at-least", 2, 1},
	"Len": {"length", 1, 2},
}

// thirdPartyModels derives the model each third-party entry must decode
// to, independently of the data files.
func thirdPartyModels() map[string]string {
	models := map[string]string{}
	for name, state := range assertionConditions {
		for _, suffix := range []string{"", "f"} {
			for _, receiver := range []string{"", "Assertions."} {
				param := "1"
				if receiver != "" {
					param = "0"
				}
				condition := param + ":" + state
				models["github.com/stretchr/testify/assert." +
					receiver +
					name +
					suffix] = "true-only-if=" +
						condition +
						" assumes-only-if=" +
						condition +
						" writes-nothing"
				models["github.com/stretchr/testify/require." +
					receiver +
					name +
					suffix] = "returns-only-if=" + condition + " writes-nothing"
			}
		}
	}
	for name, comparison := range comparisonConditions {
		for _, suffix := range []string{"", "f"} {
			for _, receiver := range []string{"", "Assertions."} {
				param, other := comparison.param, comparison.other
				if receiver != "" {
					param, other = param - 1, other - 1
				}
				condition := fmt.Sprintf(
					"%d:%s(other=%d)",
					param,
					comparison.state,
					other,
				)
				models["github.com/stretchr/testify/assert." +
					receiver +
					name +
					suffix] = "true-only-if=" +
						condition +
						" assumes-only-if=" +
						condition +
						" writes-nothing"
				models["github.com/stretchr/testify/require." +
					receiver +
					name +
					suffix] = "returns-only-if=" + condition + " writes-nothing"
			}
		}
	}
	for _, name := range
		[]string{
			"Logger.Fatal",
			"SugaredLogger.Fatal",
			"SugaredLogger.Fatalf",
			"SugaredLogger.Fatalw",
			"SugaredLogger.Fatalln",
		} {
		models["go.uber.org/zap." + name] = "noreturn"
	}
	for _, name := range []string{"New", "Newf"} {
		models["github.com/cockroachdb/errors." + name] = "0:non-nil"
	}
	models["github.com/cockroachdb/errors.Join"] = "0:from-all-params(0)"
	models["github.com/cockroachdb/errors.As"] = "requires=1 true-only-if=0:non-nil true-only-if=1:pointee-non-nil"
	convey := "github.com/smartystreets/goconvey/convey."
	// Conditions on one parameter sort by their when symbol.
	models[convey + "So"] = "returns-only-if=0:false(other=1)(when=" +
		convey +
		"ShouldBeFalse)" +
		" returns-only-if=0:nil(other=1)(when=" +
		convey +
		"ShouldBeNil)" +
		" returns-only-if=0:true(other=1)(when=" +
		convey +
		"ShouldBeTrue)" +
		" returns-only-if=0:non-nil(other=1)(when=" +
		convey +
		"ShouldNotBeNil)"
	for _, module := range []string{"gotest.tools/v3", "gotest.tools"} {
		for name, model := range
			map[string]string{
				"Assert": "returns-only-if=1:passes",
				"Check": "true-only-if=1:passes assumes-only-if=1:passes",
				"NilError": "returns-only-if=1:nil",
				"Error": "returns-only-if=1:non-nil",
				"ErrorContains": "returns-only-if=1:non-nil",
			} {
			models[module + "/assert." + name] = model
		}
	}
	return models
}

// TestThirdPartyModels pins every third-party entry to its model and
// resolves it against stubs of the module's signatures.
func TestThirdPartyModels(t *testing.T) {
	t.Parallel()

	library, err := Embedded()
	if err != nil {
		t.Fatal(err)
	}
	want := thirdPartyModels()
	got := map[string]string{}
	for _, file := range library.Files() {
		if file.Module == StandardLibrary {
			continue
		}
		for _, function := range file.Functions {
			got[function.Symbol] = describe(function)
		}
		if len(file.Globals) != 0 {
			t.Errorf("%s models globals, which no probe covers", file.Path)
		}
	}
	for _, symbol := range slices.Sorted(maps.Keys(got)) {
		if want[symbol] != got[symbol] {
			t.Errorf("%s model = %q, want %q", symbol, got[symbol], want[symbol])
		}
	}
	for _, symbol := range slices.Sorted(maps.Keys(want)) {
		if _, found := got[symbol]; !found {
			t.Errorf("no model for %s", symbol)
		}
	}

	stubs := []struct {
		path, stub, module, version string
	}{
		{
			"github.com/stretchr/testify/assert",
			"assert",
			"github.com/stretchr/testify",
			"v1.11.1",
		},
		{
			"github.com/stretchr/testify/require",
			"require",
			"github.com/stretchr/testify",
			"v1.11.1",
		},
		{"go.uber.org/zap", "zap", "go.uber.org/zap", "v1.27.0"},
		{
			"github.com/cockroachdb/errors",
			"errors",
			"github.com/cockroachdb/errors",
			"v1.14.0",
		},
		{"gotest.tools/v3/assert", "gotestassert", "gotest.tools/v3", "v3.5.2"},
		{
			"github.com/smartystreets/goconvey/convey",
			"goconvey",
			"github.com/smartystreets/goconvey",
			"v1.8.1",
		},
		{"gotest.tools/assert", "gotestassertv2", "gotest.tools", "v2.2.0+incompatible"},
	}
	environment := Environment{GoVersion: "go1.27.4"}
	for _, stub := range stubs {
		source, err := os.ReadFile(
			filepath.Join("testdata", "stubs", stub.stub, stub.stub + ".go"),
		)
		if err != nil {
			t.Fatal(err)
		}
		environment.Packages = append(
			environment.Packages,
			Package{
				Types: check(t, stub.path, string(source)),
				Module: stub.module,
				Version: stub.version,
			},
		)
	}
	resolved := library.Resolve(environment)
	if resolved.Statistics() != (Statistics{}) || resolved.Len() != len(want) {
		t.Fatalf(
			"Resolve() bound %d of %d entries with %+v",
			resolved.Len(),
			len(want),
			resolved.Statistics(),
		)
	}

	// Below every range and above every range, each file is skipped.
	for _, version := range []string{"v0.1.0", "v4.0.0"} {
		for index := range environment.Packages {
			environment.Packages[index].Version = version
		}
		if outside := library.Resolve(environment);
			outside.Len() != 0 || outside.Statistics().SkippedFiles != 6 {
			t.Fatalf(
				"Resolve() at %s bound %d entries with %+v, want every file skipped",
				version,
				outside.Len(),
				outside.Statistics(),
			)
		}
	}
}
