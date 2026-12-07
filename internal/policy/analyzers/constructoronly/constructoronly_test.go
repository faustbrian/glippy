package constructoronly_test

import (
	"strings"
	"testing"

	"golang.org/x/tools/go/analysis/analysistest"

	"github.com/faustbrian/glippy/internal/policy/analyzers/constructoronly"
)

func TestAnalyzerReportsConstructionOutsideTheDeclaringPackage(t *testing.T) {
	t.Parallel()

	analyzer, err := constructoronly.New(
		constructoronly.Options{
			Types: []string{
				"money.Amount",
				"money.Cents",
				"money.Box",
				"money.Currency",
				"money.Missing",
				"money.Legacy",
				"money.New",
			},
			Packages: []string{"ids/..."},
			AllowedPackages: []string{"allowed"},
		},
	)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	analysistest.Run(
		t,
		analysistest.TestData(),
		analyzer,
		"consumer",
		"money",
		"ids",
		"ids/sub",
		"allowed",
		"outside",
	)
}

func TestAnalyzerIsInactiveWithoutGovernedTypes(t *testing.T) {
	t.Parallel()

	analyzer, err := constructoronly.New(constructoronly.Options{})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	analysistest.Run(t, analysistest.TestData(), analyzer, "outside", "allowed")
}

func TestNewRejectsInvalidOptions(t *testing.T) {
	t.Parallel()

	for _, test := range
		[]struct {
			name string
			options constructoronly.Options
			want string
		}{
			{
				"type without a package",
				constructoronly.Options{Types: []string{"Amount"}},
				`constructor-only type "Amount" must be written as import/path.Name`,
			},
			{
				"type with a trailing dot",
				constructoronly.Options{Types: []string{"example.com/money."}},
				"must be written as import/path.Name",
			},
			{
				"type in a package tree",
				constructoronly.Options{Types: []string{"example.com/....Amount"}},
				"must be written as import/path.Name",
			},
			{
				"unclean type package",
				constructoronly.Options{
					Types: []string{"example.com//money.Amount"},
				},
				"must be written as import/path.Name",
			},
			{
				"absolute type package",
				constructoronly.Options{Types: []string{"/money.Amount"}},
				"must be written as import/path.Name",
			},
			{
				"wildcard type package",
				constructoronly.Options{Types: []string{"example.com/*.Amount"}},
				"must be written as import/path.Name",
			},
			{
				"space in type package",
				constructoronly.Options{
					Types: []string{"example .com/money.Amount"},
				},
				"must be written as import/path.Name",
			},
			{
				"unexported type",
				constructoronly.Options{
					Types: []string{"example.com/money.amount"},
				},
				`constructor-only type "example.com/money.amount" must name an exported type`,
			},
			{
				"duplicate type",
				constructoronly.Options{
					Types: []string{
						"example.com/money.Amount",
						"example.com/money.Amount",
					},
				},
				`constructor-only type "example.com/money.Amount" is listed twice`,
			},
			{
				"type covered by a package",
				constructoronly.Options{
					Types: []string{"example.com/domain/money.Amount"},
					Packages: []string{"example.com/domain/..."},
				},
				`constructor-only type "example.com/domain/money.Amount" is already governed by package "example.com/domain/..."`,
			},
			{
				"wildcard package",
				constructoronly.Options{Packages: []string{"example.com/*"}},
				`constructor-only package "example.com/*" must be an import path or a /... tree`,
			},
			{
				"captured package",
				constructoronly.Options{
					Packages: []string{"example.com/{package}"},
				},
				"must be an import path or a /... tree",
			},
			{
				"unclean package",
				constructoronly.Options{Packages: []string{"example.com/../x"}},
				`constructor-only package "example.com/../x"`,
			},
			{
				"overlapping packages",
				constructoronly.Options{
					Packages: []string{
						"example.com/domain/...",
						"example.com/domain/ids",
					},
				},
				`constructor-only package "example.com/domain/ids" overlaps "example.com/domain/..."`,
			},
			{
				"invalid allowed package",
				constructoronly.Options{
					Packages: []string{"example.com/domain/..."},
					AllowedPackages: []string{""},
				},
				`constructor-only allowed package ""`,
			},
			{
				"overlapping allowed packages",
				constructoronly.Options{
					Packages: []string{"example.com/domain/..."},
					AllowedPackages: []string{
						"example.com/wire",
						"example.com/wire/...",
					},
				},
				`constructor-only allowed package "example.com/wire/..." overlaps "example.com/wire"`,
			},
			{
				"allowed packages without governed types",
				constructoronly.Options{
					AllowedPackages: []string{"example.com/wire"},
				},
				"constructor-only allowed packages need constructor-only types or packages",
			},
		} {
		_, err := constructoronly.New(test.options)
		if err == nil || !strings.Contains(err.Error(), test.want) {
			t.Errorf("%s: New() error = %v, want %q", test.name, err, test.want)
		}
	}
}
