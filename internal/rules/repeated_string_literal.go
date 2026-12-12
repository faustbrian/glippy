package rules

import (
	"cmp"
	"fmt"
	"go/ast"
	"go/token"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

const repeatedStringLiteralID = "repeated-string-literal"

type repeatedStringLiteralRule struct{}

// NewRepeatedStringLiteralRule constructs the rule for string literals a
// package repeats where a named constant would do.
func NewRepeatedStringLiteralRule() Rule {
	return repeatedStringLiteralRule{}
}

func (repeatedStringLiteralRule) Metadata() Metadata {
	minimumLength := IntegerOption(3)
	minimumOccurrences := IntegerOption(3)
	one := int64(1)
	two := int64(2)
	limit := int64(1000)
	return Metadata{
		ID: repeatedStringLiteralID,
		Summary: "detects string literals a package repeats where a named constant would do",
		Documentation: "A string written out in several places, such as a status, a key or a header name, has to be changed in every place at once, and a typo in one copy goes unnoticed. The rule is adapted from golangci-lint's goconst with golangci-lint's defaults, and reports the first occurrence of a string literal of at least min-length characters that the package's non-test files repeat at least min-occurrences times in assignments, == and != comparisons, case clauses, return statements and composite literals. When a constant with the same value already exists, the message names it.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		Categories: []Category{CategoryStyle, CategoryMaintainability},
		Options: []OptionMetadata{
			{
				Name: "min-length",
				Summary: "minimum number of characters in a reported string",
				Kind: OptionInteger,
				Default: &minimumLength,
				Minimum: &one,
				Maximum: &limit,
			},
			{
				Name: "min-occurrences",
				Summary: "minimum number of occurrences of a reported string",
				Kind: OptionInteger,
				Default: &minimumOccurrences,
				Minimum: &two,
				Maximum: &limit,
			},
		},
		KnownLimitations: []string{
			"Literals passed as call arguments are not counted, as in goconst's default, nor are numbers, var declarations and constant declarations.",
			"Each package is counted on its own and reported once, at the first occurrence, where goconst reports once per file; test files and generated files are not counted, and a constant in a generated file is not named.",
			"As with golangci-lint's default number range, a string that parses as an integer other than 3, such as \"200\" or \"0644\", is not counted.",
			"goconst's ignore lists, number options and constant-expression evaluation have no counterpart.",
		},
		Examples: []Example{
			{
				Title: "Name the repeated value",
				Incorrect: "if status == \"pending\" { ... }\nreturn \"pending\"\njob.Status = \"pending\"",
				Correct: "const statusPending = \"pending\"\n\nif status == statusPending { ... }",
			},
		},
	}
}

// stringOccurrence is one counted string literal.
type stringOccurrence struct {
	file PackageFile
	literal *ast.BasicLit
}

func (repeatedStringLiteralRule) RunPackage(ctx *PackageContext) ([]PackageFinding, error) {
	if ctx == nil || ctx.FileSet() == nil {
		return nil, fmt.Errorf("%s requires a package", repeatedStringLiteralID)
	}
	minimumLength, found := ctx.IntegerOption("min-length")
	if !found {
		return nil, fmt.Errorf("%s requires the min-length option", repeatedStringLiteralID)
	}
	minimumOccurrences, found := ctx.IntegerOption("min-occurrences")
	if !found {
		return nil, fmt.Errorf(
			"%s requires the min-occurrences option",
			repeatedStringLiteralID,
		)
	}
	occurrences := make(map[string][]stringOccurrence)
	constants := make(map[string]string)
	var order []string
	for _, file := range ctx.Files() {
		if !file.Target() ||
			!ctx.OwnsTarget(file) ||
			file.Source() == nil ||
			strings.HasSuffix(file.Source().Path(), "_test.go") {
			continue
		}
		add := func(expression ast.Expr) {
			literal, ok := expression.(*ast.BasicLit)
			if !ok || literal.Kind != token.STRING {
				return
			}
			value, err := strconv.Unquote(literal.Value)
			if err != nil || int64(utf8.RuneCountInString(value)) < minimumLength {
				return
			}
			// golangci-lint's goconst defaults, min and max 3, drop every
			// string that parses as an integer other than 3.
			if number, err := strconv.ParseInt(value, 0, 0); err == nil && number != 3 {
				return
			}
			if _, seen := occurrences[value]; !seen {
				order = append(order, value)
			}
			occurrences[value] = append(
				occurrences[value],
				stringOccurrence{file: file, literal: literal},
			)
		}
		ast.Inspect(
			file.Syntax(),
			func(node ast.Node) bool {
				switch value := node.(type) {
				case *ast.GenDecl:
					if value.Tok == token.CONST {
						recordStringConstants(value, constants)
					}
				case *ast.AssignStmt:
					for _, expression := range value.Rhs {
						add(expression)
					}
				case *ast.BinaryExpr:
					if value.Op == token.EQL || value.Op == token.NEQ {
						add(value.X)
						add(value.Y)
					}
				case *ast.CaseClause:
					for _, expression := range value.List {
						add(expression)
					}
				case *ast.ReturnStmt:
					for _, expression := range value.Results {
						add(expression)
					}
				case *ast.CompositeLit:
					for _, element := range value.Elts {
						if pair, ok := element.(*ast.KeyValueExpr); ok {
							add(pair.Key)
							add(pair.Value)
							continue
						}
						add(element)
					}
				}
				return true
			},
		)
	}
	var findings []PackageFinding
	for _, value := range order {
		found := occurrences[value]
		if int64(len(found)) < minimumOccurrences {
			continue
		}
		first := slices.MinFunc(
			found,
			func(left, right stringOccurrence) int {
				return cmp.Or(
					cmp.Compare(
						left.file.Source().Path(),
						right.file.Source().Path(),
					),
					cmp.Compare(left.literal.Pos(), right.literal.Pos()),
				)
			},
		)
		range_, err := first.file.Range(first.literal)
		if err != nil {
			return nil, err
		}
		message := fmt.Sprintf(
			"string %s has %d occurrences, make it a constant",
			first.literal.Value,
			len(found),
		)
		help := "declare a named constant for the value and use it in every place"
		if name, exists := constants[value]; exists {
			message = fmt.Sprintf(
				"string %s has %d occurrences, but constant %s already holds it",
				first.literal.Value,
				len(found),
				name,
			)
			help = "use the existing constant in every place"
		}
		findings = append(
			findings,
			PackageFinding{
				File: first.file,
				Finding: Finding{
					MessageKey: repeatedStringLiteralID,
					Message: message,
					Range: range_,
					Help: help,
				},
			},
		)
	}
	return findings, nil
}

// recordStringConstants records the first constant declared with each
// string literal value.
func recordStringConstants(declaration *ast.GenDecl, constants map[string]string) {
	for _, spec := range declaration.Specs {
		values := spec.(*ast.ValueSpec)
		for index, expression := range values.Values {
			literal, ok := expression.(*ast.BasicLit)
			if !ok || literal.Kind != token.STRING {
				continue
			}
			value, err := strconv.Unquote(literal.Value)
			if _, exists := constants[value]; err == nil && !exists {
				constants[value] = values.Names[index].Name
			}
		}
	}
}
