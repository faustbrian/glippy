package rulecatalog_test

import (
	"go/ast"
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
)

const embeddedFieldInExportedStructInput = `package sample

import (
	"io"
	"sync"
)

type base struct{}

type Client struct {
	*base
	io.Reader
	sync.Mutex
	name string
}

type Generic[T any] struct {
	base
	value T
}

type (
	Server struct {
		base
		port int
	}
	hidden struct {
		base
	}
)

type Plain struct {
	inner base
}

type Alias = struct{ base }

func local() {
	type Local struct {
		base
	}
	_ = Local{}
}
`

func TestEmbeddedFieldInExportedStructReportsEmbeddedTypes(t *testing.T) {
	t.Parallel()

	result := runOnePedanticRule(
		t,
		"embedded-field-in-exported-struct",
		embeddedFieldInExportedStructInput,
	)
	assertRuleRanges(
		t,
		embeddedFieldInExportedStructInput,
		result,
		"embedded-field-in-exported-struct",
		"embedded-field-in-exported-struct",
		[]string{"*base", "io.Reader", "sync.Mutex", "base", "base"},
	)
	diagnostics := result.Files[0].Diagnostics
	if diagnostics[0].Message !=
		"exported struct Client embeds *base, which promotes its fields and methods into Client's API" ||
		diagnostics[3].Message !=
			"exported struct Generic embeds base, which promotes its fields and methods into Generic's API" {
		t.Fatalf("embedded-field-in-exported-struct diagnostics = %#v", diagnostics)
	}
}

func TestEmbeddedFieldInExportedStructSkipsMainAndTests(t *testing.T) {
	t.Parallel()

	for name, files := range
		map[string]map[string]string{
			"main": {
				"main.go": "package main\n\ntype base struct{}\n\ntype Config struct{ base }\n\nfunc main() {}\n",
			},
			"test": {
				"sample.go": "package sample\n",
				"sample_test.go": "package sample\n\ntype base struct{}\n\ntype Fake struct{ base }\n",
			},
		} {
		result := runRuleWithOptions(t, "embedded-field-in-exported-struct", files, nil)
		for _, file := range result.Files {
			if len(file.Diagnostics) != 0 {
				t.Fatalf(
					"%s: embedded-field-in-exported-struct = %#v",
					name,
					file.Diagnostics,
				)
			}
		}
	}
}

func TestEmbeddedFieldInExportedStructRejectsUnexpectedInput(t *testing.T) {
	t.Parallel()

	rule := rules.NewEmbeddedFieldInExportedStructRule().(rules.TypesRule)
	if _, err := rule.RunTypes(nil, &ast.TypeSpec{}); err == nil {
		t.Fatal("embedded-field-in-exported-struct accepted a missing context")
	}
}
