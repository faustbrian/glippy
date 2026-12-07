package rulecatalog_test

import (
	"go/ast"
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
)

const unprefixedUnexportedGlobalInput = `package sample

import "errors"

const defaultPort = 8080

var (
	cache = map[string]int{}
	_limit = 10
	Exported = 1
	_ = cache
)

var errMissing = errors.New("missing")

var errorCount = 0

var errLimit = 3

const (
	_maxRetries = 3
	minRetries, _ = 1, 2
)

func use() int {
	local := 1
	return local + defaultPort + _limit + errorCount + errLimit + _maxRetries + minRetries
}
`

func TestUnprefixedUnexportedGlobalReportsPackageNamesWithoutUnderscore(t *testing.T) {
	t.Parallel()

	result := runOnePedanticRule(
		t,
		"unprefixed-unexported-global",
		unprefixedUnexportedGlobalInput,
	)
	assertDiagnosticTexts(
		t,
		unprefixedUnexportedGlobalInput,
		result,
		"unprefixed-unexported-global",
		"defaultPort",
		"cache",
		"errorCount",
		"errLimit",
		"minRetries",
	)
	first := result.Files[0].Diagnostics[0]
	if first.MessageKey != "unprefixed-unexported-global" ||
		first.Message !=
			"unexported package-level constant defaultPort should be prefixed with _, as in _defaultPort" {
		t.Fatalf("unprefixed-unexported-global diagnostic = %#v", first)
	}
	if message := result.Files[0].Diagnostics[1].Message;
		message !=
			"unexported package-level variable cache should be prefixed with _, as in _cache" {
		t.Fatalf("unprefixed-unexported-global message = %q", message)
	}
}

func TestUnprefixedUnexportedGlobalRejectsUnexpectedInput(t *testing.T) {
	t.Parallel()

	rule := rules.NewUnprefixedUnexportedGlobalRule().(rules.TypesRule)
	if _, err := rule.RunTypes(nil, &ast.File{}); err == nil {
		t.Fatal("unprefixed-unexported-global accepted a missing context")
	}
}
