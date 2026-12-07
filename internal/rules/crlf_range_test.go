package rules_test

import (
	"go/ast"
	"go/token"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
	"github.com/faustbrian/glippy/internal/source"
)

// crlfRangeInput holds a raw string and a block comment that each span
// carriage returns, which go/scanner strips from BasicLit.Value and
// Comment.Text.
const crlfRangeInput = "package sample\r\n\r\n" +
	"/* first\r\n   second */\r\n" +
	"var text = `a\r\nb\r\nc`\r\n" +
	"var tagged struct {\r\n\tField int `json:\"field\r\n\"`\r\n}\r\n"

type crlfRangeCase struct {
	name string
	node func(*ast.File) ast.Node
	want string
}

func crlfRangeCases() []crlfRangeCase {
	return []crlfRangeCase{
		{
			name: "raw string",
			node: func(syntax *ast.File) ast.Node {
				var found ast.Node
				ast.Inspect(
					syntax,
					func(node ast.Node) bool {
						if literal, ok := node.(*ast.BasicLit);
							ok &&
								strings.HasPrefix(
									literal.Value,
									"`a",
								) {
							found = literal
						}
						return found == nil
					},
				)
				return found
			},
			want: "`a\r\nb\r\nc`",
		},
		{
			name: "block comment",
			node: func(syntax *ast.File) ast.Node {
				return syntax.Comments[0].List[0]
			},
			want: "/* first\r\n   second */",
		},
		{
			name: "comment group",
			node: func(syntax *ast.File) ast.Node {
				return syntax.Comments[0]
			},
			want: "/* first\r\n   second */",
		},
		{
			name: "field ending in a raw tag",
			node: func(syntax *ast.File) ast.Node {
				var found ast.Node
				ast.Inspect(
					syntax,
					func(node ast.Node) bool {
						if field, ok := node.(*ast.Field);
							ok && field.Tag != nil {
							found = field
						}
						return found == nil
					},
				)
				return found
			},
			want: "Field int `json:\"field\r\n\"`",
		},
		{
			name: "declaration ending in a raw string",
			node: func(syntax *ast.File) ast.Node {
				return syntax.Decls[0]
			},
			want: "var text = `a\r\nb\r\nc`",
		},
	}
}

func readCRLFRangeSyntax(t *testing.T, read func(*source.File, *token.FileSet, *ast.File)) {
	t.Helper()
	file, err := source.Load("sample.go", []byte(crlfRangeInput))
	if err != nil {
		t.Fatal(err)
	}
	if err := file.ReadSyntaxView(
		func(fileSet *token.FileSet, syntax *ast.File) error {
			read(file, fileSet, syntax)
			return nil
		},
	);
		err != nil {
		t.Fatal(err)
	}
}

func assertCRLFRange(t *testing.T, name string, got source.Range, err error, want string) {
	t.Helper()
	start := strings.Index(crlfRangeInput, want)
	if err != nil || got != (source.Range{Start: start, End: start + len(want)}) {
		t.Fatalf(
			"%s range = %#v, %v, want [%d,%d) %q",
			name,
			got,
			err,
			start,
			start + len(want),
			want,
		)
	}
}

func TestContextRangeCoversCarriageReturnsInRawStringsAndBlockComments(t *testing.T) {
	t.Parallel()

	readCRLFRangeSyntax(
		t,
		func(file *source.File, _ *token.FileSet, syntax *ast.File) {
			ctx := rules.NewContext(file, rules.OptionSet{})
			for _, test := range crlfRangeCases() {
				got, err := ctx.Range(test.node(syntax))
				assertCRLFRange(t, test.name, got, err, test.want)
			}
		},
	)
}

func TestTypesContextRangeCoversCarriageReturnsInRawStringsAndBlockComments(t *testing.T) {
	t.Parallel()

	readCRLFRangeSyntax(
		t,
		func(file *source.File, fileSet *token.FileSet, syntax *ast.File) {
			ctx := rules.NewTypesContext(
				file,
				syntax,
				fileSet,
				"sample",
				nil,
				nil,
				false,
				rules.OptionSet{},
				nil,
			)
			for _, test := range crlfRangeCases() {
				got, err := ctx.Range(test.node(syntax))
				assertCRLFRange(t, test.name, got, err, test.want)
			}
		},
	)
}

func TestPackageFileRangeCoversCarriageReturnsInRawStringsAndBlockComments(t *testing.T) {
	t.Parallel()

	readCRLFRangeSyntax(
		t,
		func(file *source.File, fileSet *token.FileSet, syntax *ast.File) {
			packageFile := rules.NewPackageFile(file, syntax, fileSet, true)
			for _, test := range crlfRangeCases() {
				got, err := packageFile.Range(test.node(syntax))
				assertCRLFRange(t, test.name, got, err, test.want)
			}
		},
	)
}

func TestContextRangeKeepsLineCommentsAndPositionRangesExact(t *testing.T) {
	t.Parallel()

	input := "package sample\r\n\r\n// note\r\nvar text = `a\r\nb`\r\n"
	file, err := source.Load("sample.go", []byte(input))
	if err != nil {
		t.Fatal(err)
	}
	if err := file.ReadSyntaxView(
		func(_ *token.FileSet, syntax *ast.File) error {
			ctx := rules.NewContext(file, rules.OptionSet{})
			comment := syntax.Comments[0].List[0]
			got, err := ctx.Range(comment)
			start := strings.Index(input, "// note")
			if err != nil ||
				got != (source.Range{Start: start, End: start + len("// note")}) {
				t.Fatalf("line comment range = %#v, %v", got, err)
			}
			// PositionRange maps exactly the positions it is given, so a
			// rule can still name a span inside one token.
			literal := syntax.Decls[0].(*ast.GenDecl).Specs[0].(*ast.ValueSpec).Values[0]
			inner, err := ctx.PositionRange(literal.Pos(), literal.Pos() + 2)
			literalStart := strings.Index(input, "`a")
			if err != nil ||
				inner !=
					(source.Range{Start: literalStart, End: literalStart + 2}) {
				t.Fatalf("inner position range = %#v, %v", inner, err)
			}
			return nil
		},
	);
		err != nil {
		t.Fatal(err)
	}
}
