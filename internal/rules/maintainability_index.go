package rules

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"math"

	"github.com/faustbrian/glippy/internal/source"
)

const (
	maintainabilityIndexID = "maintainability-index"
	maintainabilityMinimumOption = "minimum"
)

type maintainabilityIndexRule struct{}

// NewMaintainabilityIndexRule constructs the rule for functions whose
// maintainability index falls below a minimum.
func NewMaintainabilityIndexRule() Rule {
	return maintainabilityIndexRule{}
}

func (maintainabilityIndexRule) Metadata() Metadata {
	defaultMinimum := IntegerOption(20)
	lowest := int64(1)
	highest := int64(100)
	includeTests := BooleanOption(false)
	return Metadata{
		ID: maintainabilityIndexID,
		Summary: "detects function declarations with a low maintainability index",
		Documentation: "The maintainability index combines a function's Halstead volume, its cyclomatic complexity and its line count into one score from 0 to 100: max(0, (171 - 5.2 ln(volume) - 0.23 complexity - 16.2 ln(lines)) * 100 / 171), truncated. A low score marks a long function dense with operators and operands as well as branches. The rule is a port of golangci-lint's maintidx, which implements the formula as yagipy/maintidx v1.0.0 does, and reports a function declaration whose index is below the minimum, 20 by default as in maintidx.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetComplexity},
		MinimumGoVersion: "1.25",
		Requirement: RequireSyntax,
		NodeInterests: []NodeKind{NodeFile},
		Categories: []Category{CategoryComplexity, CategoryMaintainability},
		Options: []OptionMetadata{
			{
				Name: maintainabilityMinimumOption,
				Summary: "lowest permitted maintainability index",
				Kind: OptionInteger,
				Default: &defaultMinimum,
				Minimum: &lowest,
				Maximum: &highest,
			},
			{
				Name: "include-tests",
				Summary: "analyze functions declared in _test.go files",
				Kind: OptionBoolean,
				Default: &includeTests,
			},
		},
		KnownLimitations: []string{
			"Operators and operands are counted exactly as maintidx counts them, including its quirks: an index expression counts as braces, and an identifier that the parser does not resolve within the file, such as a package name, a field or method selected from a value, a builtin, or a declaration in another file, counts as an operator rather than an operand. The file is parsed a second time, with object resolution, to reproduce this.",
			"Like maintidx, a declaration is measured with the closures inside it, function literals are not measured on their own, and lines are counted from the func keyword to the closing brace as //line directives report them; a function whose directives put its end before its start is skipped.",
			"In a cgo file the original source is measured, while golangci-lint measures the code the cgo tool generates, so a function that calls C gets a different score.",
		},
		Examples: []Example{
			{
				Title: "Split a long, dense function",
				Incorrect: "func process(input Input) Output { /* hundreds of lines of branching arithmetic */ }",
				Correct: "func process(input Input) Output { return finish(transform(validate(input))) }",
			},
		},
	}
}

func (maintainabilityIndexRule) RunSyntax(ctx *Context, node ast.Node) ([]Finding, error) {
	if _, ok := node.(*ast.File); !ok || ctx == nil || ctx.File() == nil {
		return nil, fmt.Errorf(
			"%s requires a file and source context",
			maintainabilityIndexID,
		)
	}
	eligible, err := complexityFileEligible(ctx)
	if err != nil || !eligible {
		return nil, err
	}
	minimum, found := ctx.IntegerOption(maintainabilityMinimumOption)
	if !found {
		return nil, fmt.Errorf("%s requires the minimum option", maintainabilityIndexID)
	}
	// maintidx tells operands from operators by the parser's object
	// resolution, which the shared syntax tree skips.
	fileSet := token.NewFileSet()
	resolved, err := parser.ParseFile(
		fileSet,
		ctx.File().Path(),
		ctx.File().Bytes(),
		parser.Mode(0),
	)
	if err != nil {
		return nil, fmt.Errorf(
			"%s could not parse %s: %w",
			maintainabilityIndexID,
			ctx.File().Path(),
			err,
		)
	}
	var findings []Finding
	for _, declaration := range resolved.Decls {
		function, ok := declaration.(*ast.FuncDecl)
		if !ok {
			continue
		}
		start := fileSet.Position(function.Pos()).Line
		end := fileSet.Position(function.End()).Line
		if end < start {
			// A //line directive inside the function moved its end before
			// its start, where maintidx's logarithm is undefined.
			continue
		}
		index, volume, complexity := maintainabilityIndex(function, end - start + 1)
		if int64(index) >= minimum {
			continue
		}
		name := fileSet.Position(function.Name.Pos()).Offset
		findings = append(
			findings,
			Finding{
				MessageKey: maintainabilityIndexID,
				Message: fmt.Sprintf(
					"function has too low a maintainability index (%d/%d; Halstead volume %.2f, cyclomatic complexity %d)",
					index,
					minimum,
					volume,
					complexity,
				),
				Range: source.Range{
					Start: name,
					End: name + len(function.Name.Name),
				},
				Help: "split the function into smaller ones, or simplify its branches and expressions",
			},
		)
	}
	return findings, nil
}

// maintainabilityIndex computes maintidx's index of a function declaration
// spanning lines lines, with the Halstead volume and cyclomatic complexity
// it combines. The volume is never zero, since every declaration counts at
// least the func keyword and its parentheses.
func maintainabilityIndex(function *ast.FuncDecl, lines int) (int, float64, int) {
	counts := halsteadCounts{operators: map[string]int{}, operands: map[string]int{}}
	complexity := 1
	ast.Inspect(
		function,
		func(node ast.Node) bool {
			if node != nil {
				complexity += maintidxDecision(node)
				counts.add(node)
			}
			return true
		},
	)
	volume := counts.volume()
	value := 171 -
		5.2 * math.Log(volume) -
		0.23 * float64(complexity) -
		16.2 * math.Log(float64(lines))
	return int(math.Max(0, value * 100 / 171)), volume, complexity
}

// maintidxDecision counts a decision point as maintidx's cyclomatic
// complexity does, closures included.
func maintidxDecision(node ast.Node) int {
	switch value := node.(type) {
	case *ast.IfStmt, *ast.ForStmt, *ast.RangeStmt:
		return 1
	case *ast.CaseClause:
		if value.List != nil {
			return 1
		}
	case *ast.CommClause:
		if value.Comm != nil {
			return 1
		}
	case *ast.BinaryExpr:
		if value.Op == token.LAND || value.Op == token.LOR {
			return 1
		}
	}
	return 0
}

// halsteadCounts holds how often maintidx sees each operator and operand.
type halsteadCounts struct {
	operators map[string]int
	operands map[string]int
}

// volume is the Halstead volume, length times log2 of vocabulary.
func (c halsteadCounts) volume() float64 {
	length := 0
	for _, count := range c.operators {
		length += count
	}
	for _, count := range c.operands {
		length += count
	}
	return float64(length) * math.Log2(float64(len(c.operators) + len(c.operands)))
}

// token counts a token as an operator when Go classifies it as one and as
// an operand otherwise, as maintidx does for keywords such as var.
func (c halsteadCounts) token(tok token.Token) {
	if tok.IsOperator() {
		c.operators[tok.String()]++
		return
	}
	c.operands[tok.String()]++
}

// add counts node's operators and operands as yagipy/maintidx v1.0.0 does.
func (c halsteadCounts) add(node ast.Node) {
	switch value := node.(type) {
	case *ast.FuncDecl:
		if value.Recv == nil {
			c.operators[value.Name.Name]++
		} else {
			c.operators["()"]++
		}
	case *ast.GenDecl:
		if value.Lparen.IsValid() {
			c.operators["()"]++
		}
		c.token(value.Tok)
	case *ast.ParenExpr, *ast.TypeAssertExpr, *ast.CallExpr:
		c.operators["()"]++
		if call, ok := value.(*ast.CallExpr); ok && call.Ellipsis.IsValid() {
			c.operators["..."]++
		}
	case *ast.IndexExpr, *ast.CompositeLit:
		// maintidx counts an index expression's brackets as braces.
		c.operators["{}"]++
	case *ast.SliceExpr:
		c.operators["[]"]++
	case *ast.StarExpr:
		c.operators["*"]++
	case *ast.UnaryExpr:
		c.token(value.Op)
	case *ast.BinaryExpr:
		c.operators[value.Op.String()]++
	case *ast.KeyValueExpr:
		c.operators[":"]++
	case *ast.BasicLit:
		c.operands[value.Value]++
	case *ast.Ident:
		if value.Obj == nil {
			c.operators[value.Name]++
		} else if value.Obj.Kind != ast.Fun {
			c.operands[value.Name]++
		}
	case *ast.Ellipsis:
		c.operators["..."]++
	case *ast.FuncType:
		if value.Func.IsValid() {
			c.operators["func"]++
		}
		c.operators["()"]++
	case *ast.ChanType:
		c.operators["chan"]++
		if value.Arrow.IsValid() {
			c.operators["<-"]++
		}
	case *ast.SendStmt:
		c.operators["<-"]++
	case *ast.IncDecStmt:
		c.operators[value.Tok.String()]++
	case *ast.AssignStmt:
		c.operators[value.Tok.String()]++
	case *ast.GoStmt:
		c.operators["go"]++
	case *ast.DeferStmt:
		c.operators["defer"]++
	case *ast.ReturnStmt:
		c.operators["return"]++
	case *ast.BranchStmt:
		c.token(value.Tok)
	case *ast.BlockStmt:
		c.operators["{}"]++
	case *ast.IfStmt:
		c.operators["if"]++
		if value.Else != nil {
			c.operators["else"]++
		}
	case *ast.SwitchStmt:
		c.operators["switch"]++
	case *ast.SelectStmt:
		c.operators["select"]++
	case *ast.ForStmt:
		c.operators["for"]++
	case *ast.RangeStmt:
		c.operators["for"]++
		if value.Key != nil {
			c.token(value.Tok)
		}
		c.operators["range"]++
	case *ast.CaseClause:
		if value.List == nil {
			c.operators["default"]++
		}
		c.operators[":"]++
	}
}
