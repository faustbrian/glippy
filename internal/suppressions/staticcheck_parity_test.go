package suppressions_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/suppressions"
)

// staticcheckMappingExceptions lists checks whose //lint:ignore mapping may
// differ from the parity table, each with the reason.
var staticcheckMappingExceptions = map[string]string{
	"SA1024": "exact-suffix-as-cutset reports the HasSuffix-guarded TrimRight calls Staticcheck reports as SA1024; it stays out of the table so staticcheck.conf migration does not toggle a nursery rule.",
	"SA4016": "bad-bit-mask reports comparisons of x & 0 that Staticcheck reports as SA4016; it stays out of the table because no Staticcheck check owns its other findings.",
}

// TestStaticcheckRulesMatchTheParityTable keeps the directive mapping and
// tools/staticcheckparity's table in step: a covered or partial check maps
// to exactly its table rules, so a //lint:ignore written for Staticcheck
// keeps waiving the Glippy finding, and no other check is mapped.
func TestStaticcheckRulesMatchTheParityTable(t *testing.T) {
	t.Parallel()

	table := parityTable(t)
	mapped := suppressions.StaticcheckRules()
	for check, entry := range table {
		if _, excepted := staticcheckMappingExceptions[check]; excepted {
			continue
		}
		rules, found := mapped[check]
		reported := entry.status == "Covered" || entry.status == "Partial"
		switch {
		case reported && !found:
			t.Errorf(
				"%s is %s in the parity table but has no directive mapping",
				check,
				entry.status,
			)
		case reported && !sameRules(rules, entry.rules):
			t.Errorf("%s maps to %q, the parity table to %q", check, rules, entry.rules)
		case !reported && found:
			t.Errorf(
				"%s is %s in the parity table but maps to %q",
				check,
				entry.status,
				rules,
			)
		}
	}
	for check := range mapped {
		if _, listed := table[check]; !listed {
			t.Errorf("%s is mapped but not in the parity table", check)
		}
	}
	for check, reason := range staticcheckMappingExceptions {
		entry, listed := table[check]
		switch {
		case !listed:
			t.Errorf("exception %s is not in the parity table", check)
		case strings.TrimSpace(reason) == "":
			t.Errorf("exception %s gives no reason", check)
		case sameRules(mapped[check], entry.rules):
			t.Errorf("exception %s matches the parity table and is stale", check)
		}
	}
}

type parityEntry struct {
	status string
	rules []string
}

// parityTable reads the checks variable of tools/staticcheckparity, a
// nested module this package cannot import.
func parityTable(t *testing.T) map[string]parityEntry {
	t.Helper()
	file, err := parser.ParseFile(
		token.NewFileSet(),
		"../../tools/staticcheckparity/checks.go",
		nil,
		0,
	)
	if err != nil {
		t.Fatal(err)
	}
	table := make(map[string]parityEntry)
	ast.Inspect(
		file,
		func(node ast.Node) bool {
			literal, ok := node.(*ast.CompositeLit)
			if !ok || literal.Type != nil {
				return true
			}
			var id string
			var entry parityEntry
			for _, element := range literal.Elts {
				field, ok := element.(*ast.KeyValueExpr)
				if !ok {
					return true
				}
				switch field.Key.(*ast.Ident).Name {
				case "ID":
					id = unquote(t, field.Value)
				case "Status":
					entry.status = field.Value.(*ast.Ident).Name
				case "Rules":
					for _, rule := range field.Value.(*ast.CompositeLit).Elts {
						entry.rules = append(entry.rules, unquote(t, rule))
					}
				}
			}
			if id != "" {
				table[id] = entry
			}
			return false
		},
	)
	if len(table) < 150 {
		t.Fatalf("read %d checks from the parity table", len(table))
	}
	return table
}

func unquote(t *testing.T, expression ast.Expr) string {
	t.Helper()
	value, err := strconv.Unquote(expression.(*ast.BasicLit).Value)
	if err != nil {
		t.Fatal(err)
	}
	return value
}

func sameRules(left, right []string) bool {
	left, right = slices.Clone(left), slices.Clone(right)
	slices.Sort(left)
	slices.Sort(right)
	return slices.Equal(left, right)
}
