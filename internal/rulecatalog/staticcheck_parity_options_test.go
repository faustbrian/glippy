package rulecatalog_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/faustbrian/glippy/internal/config"
	"github.com/faustbrian/glippy/internal/rulecatalog"
)

// parityOptions reads the parityOptions map literal from the parity tool's
// config.go, failing on any entry that is not a string key and value.
func parityOptions(t *testing.T) map[string]string {
	t.Helper()
	path := filepath.Join("..", "..", "tools", "staticcheckparity", "config.go")
	file, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	var literal *ast.CompositeLit
	for _, declaration := range file.Decls {
		general, ok := declaration.(*ast.GenDecl)
		if !ok || general.Tok != token.VAR {
			continue
		}
		for _, spec := range general.Specs {
			value := spec.(*ast.ValueSpec)
			if len(value.Names) == 1 &&
				value.Names[0].Name == "parityOptions" &&
				len(value.Values) == 1 {
				literal, _ = value.Values[0].(*ast.CompositeLit)
			}
		}
	}
	if literal == nil || len(literal.Elts) == 0 {
		t.Fatalf("%s has no parityOptions map literal", path)
	}
	options := make(map[string]string, len(literal.Elts))
	for index, element := range literal.Elts {
		entry, ok := element.(*ast.KeyValueExpr)
		if !ok {
			t.Fatalf("parityOptions entry %d is not a key and value", index)
		}
		key, keyOK := entry.Key.(*ast.BasicLit)
		value, valueOK := entry.Value.(*ast.BasicLit)
		if !keyOK || !valueOK || key.Kind != token.STRING || value.Kind != token.STRING {
			t.Fatalf("parityOptions entry %d is not a string literal pair", index)
		}
		rule, err := strconv.Unquote(key.Value)
		if err != nil {
			t.Fatal(err)
		}
		block, err := strconv.Unquote(value.Value)
		if err != nil {
			t.Fatal(err)
		}
		options[rule] = block
	}
	return options
}

// TestStaticcheckParityOptionsAreValidGlippyConfiguration keeps the rule
// options that the staticcheck.conf migration and the parity harness write
// in step with the registered option schemas, which the tools module cannot
// import.
func TestStaticcheckParityOptionsAreValidGlippyConfiguration(t *testing.T) {
	t.Parallel()

	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	options := config.ParseOptions{
		KnownRules: registry.IDs(),
		RuleOptions: registry.OptionSchemas(),
	}
	for rule, block := range parityOptions(t) {
		input := "version = 1\n\n[lint.rules]\n" +
			strconv.Quote(rule) +
			" = \"warn\"\n\n[lint.rule-options." +
			strconv.Quote(rule) +
			"]\n" +
			block
		if _, err := config.Parse("glippy.toml", []byte(input), options); err != nil {
			t.Errorf("parityOptions[%q] is not valid configuration: %v", rule, err)
		}
	}
}
