package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
)

type byteRuneIndexMixRule struct{}

// NewByteRuneIndexMixRule constructs the rule for byte offsets used on rune
// slices and rune counts used on strings.
func NewByteRuneIndexMixRule() Rule {
	return byteRuneIndexMixRule{}
}

// byteOffsetFunctions return byte offsets into their first argument.
var byteOffsetFunctions = []string{
	"Index",
	"IndexByte",
	"IndexRune",
	"IndexAny",
	"IndexFunc",
	"LastIndex",
	"LastIndexByte",
	"LastIndexAny",
	"LastIndexFunc",
}

func (byteRuneIndexMixRule) Metadata() Metadata {
	return Metadata{
		ID: "byte-rune-index-mix",
		Summary: "detects byte offsets used to index a rune slice of the same string, and rune counts used to index the string",
		Documentation: "strings.Index and len(s) count bytes, while []rune(s) and utf8.RuneCountInString(s) count characters. They agree only for ASCII, so []rune(s)[strings.Index(s, \":\")] or s[:utf8.RuneCountInString(s)-1] gives the wrong character, or panics, as soon as the text holds ä, ö or å. The rule reports an index or slice bound on a rune slice converted from a string s whose value is a byte offset into s, a strings Index function on s or len(s), and an index or slice bound on s itself whose value is a rune count of s, utf8.RuneCountInString(s), len([]rune(s)) or the length of a rune slice converted from s. Offsets and counts may add or subtract a constant, and a byte offset may also add the byte length of a string. Local variables assigned once are followed.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFile},
		Categories: []Category{CategoryCorrectness, CategorySuspicious},
		KnownLimitations: []string{
			"Strings and rune slices are matched through plain variables within one top-level function; a value passed through a field, a call or a second variable is not followed, and a variable written more than once, through a range assignment or through its address is not followed.",
			"A rune count is matched to its string only when the string variable is written at most once in the function, so a count taken before the string is reassigned is not reported.",
			"A string known to be ASCII, such as a validated identifier, is still reported; convert the offset deliberately or suppress it with a reason.",
			"No fix is offered, because whether to count bytes or characters is a program decision.",
		},
		Examples: []Example{
			{
				Title: "Count characters on both sides",
				Incorrect: "runes := []rune(name)\ninitial := runes[:strings.Index(name, \" \")]",
				Correct: "first, _, _ := strings.Cut(name, \" \")\ninitial := []rune(first)",
			},
		},
	}
}

func (byteRuneIndexMixRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	if ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf("byte-rune-index-mix requires type information")
	}
	file, _ := node.(*ast.File)
	if file == nil {
		return nil, fmt.Errorf("byte-rune-index-mix requires a file")
	}
	info := ctx.Info()
	findings := make([]Finding, 0)
	for _, declaration := range file.Decls {
		function, _ := declaration.(*ast.FuncDecl)
		if function == nil || function.Body == nil {
			continue
		}
		singles, writes := byteRuneSingleAssignments(info, function.Body)
		type use struct {
			operand ast.Expr
			bound ast.Expr
		}
		var uses []use
		ast.Inspect(
			function.Body,
			func(node ast.Node) bool {
				switch node := node.(type) {
				case *ast.IndexExpr:
					uses = append(uses, use{operand: node.X, bound: node.Index})
				case *ast.SliceExpr:
					for _, bound := range
						[]ast.Expr{node.Low, node.High, node.Max} {
						if bound != nil {
							uses = append(
								uses,
								use{operand: node.X, bound: bound},
							)
						}
					}
				}
				return true
			},
		)
		for _, current := range uses {
			message := ""
			if source := runeSliceSource(info, singles, current.operand);
				source != nil &&
					byteOffsetOf(info, singles, current.bound) == source {
				message = fmt.Sprintf(
					"%s indexes a rune slice of %s with a byte offset into %s",
					types.ExprString(current.bound),
					source.Name(),
					source.Name(),
				)
			} else if source := stringVariable(info, current.operand);
				source != nil &&
					len(writes[source]) <= 1 &&
					runeCountOf(info, singles, writes, current.bound) ==
						source {
				message = fmt.Sprintf(
					"%s indexes the bytes of %s with a count of its characters",
					types.ExprString(current.bound),
					source.Name(),
				)
			}
			if message == "" {
				continue
			}
			range_, err := ctx.Range(current.bound)
			if err != nil {
				return nil, err
			}
			findings = append(
				findings,
				Finding{
					MessageKey: "byte-rune-index-mix",
					Message: message,
					Range: range_,
					Help: "count bytes or characters on both sides; they differ for non-ASCII text such as ä, ö and å",
				},
			)
		}
	}
	return findings, nil
}

// byteRuneSingleAssignments maps each local variable assigned exactly once in body,
// by := or var, to its value, and records where every variable is written:
// each assignment, increment, range assignment and address taken.
func byteRuneSingleAssignments(
	info *types.Info,
	body *ast.BlockStmt,
) (map[types.Object]ast.Expr, map[types.Object][]token.Pos) {
	values := make(map[types.Object]ast.Expr)
	writes := make(map[types.Object][]token.Pos)
	record := func(target ast.Expr, value ast.Expr) {
		identifier, _ := ast.Unparen(target).(*ast.Ident)
		if identifier == nil {
			return
		}
		object := info.ObjectOf(identifier)
		if object == nil {
			return
		}
		writes[object] = append(writes[object], identifier.Pos())
		values[object] = value
	}
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			switch node := node.(type) {
			case *ast.AssignStmt:
				for index, target := range node.Lhs {
					var value ast.Expr
					if len(node.Lhs) == len(node.Rhs) &&
						node.Tok == token.DEFINE {
						value = node.Rhs[index]
					}
					record(target, value)
				}
			case *ast.IncDecStmt:
				record(node.X, nil)
			case *ast.RangeStmt:
				for _, target := range []ast.Expr{node.Key, node.Value} {
					if target != nil {
						record(target, nil)
					}
				}
			case *ast.ValueSpec:
				for index, name := range node.Names {
					var value ast.Expr
					if len(node.Values) == len(node.Names) {
						value = node.Values[index]
					}
					record(name, value)
				}
			case *ast.UnaryExpr:
				if node.Op == token.AND {
					record(node.X, nil)
				}
			}
			return true
		},
	)
	for object, positions := range writes {
		if len(positions) != 1 || values[object] == nil {
			delete(values, object)
		}
	}
	return values, writes
}

// resolve follows a once-assigned local variable to its value.
func resolve(info *types.Info, singles map[types.Object]ast.Expr, expression ast.Expr) ast.Expr {
	expression = ast.Unparen(expression)
	if identifier, _ := expression.(*ast.Ident); identifier != nil {
		if value, found := singles[info.ObjectOf(identifier)]; found {
			return ast.Unparen(value)
		}
	}
	return expression
}

// stringVariable returns the string variable expression names.
func stringVariable(info *types.Info, expression ast.Expr) types.Object {
	identifier, _ := ast.Unparen(expression).(*ast.Ident)
	if identifier == nil {
		return nil
	}
	variable, _ := info.ObjectOf(identifier).(*types.Var)
	if variable == nil {
		return nil
	}
	basic, _ := variable.Type().Underlying().(*types.Basic)
	if basic == nil || basic.Info() & types.IsString == 0 {
		return nil
	}
	return variable
}

// runeSliceSource returns the string variable s when expression is
// []rune(s), directly or through a once-assigned variable.
func runeSliceSource(
	info *types.Info,
	singles map[types.Object]ast.Expr,
	expression ast.Expr,
) types.Object {
	call, _ := resolve(info, singles, expression).(*ast.CallExpr)
	if call == nil || len(call.Args) != 1 {
		return nil
	}
	conversion, found := info.Types[call.Fun]
	if !found || !conversion.IsType() {
		return nil
	}
	slice, _ := conversion.Type.Underlying().(*types.Slice)
	if slice == nil {
		return nil
	}
	element, _ := slice.Elem().Underlying().(*types.Basic)
	if element == nil || element.Kind() != types.Int32 {
		return nil
	}
	return stringVariable(info, call.Args[0])
}

// withoutConstantOffset strips a constant added to or subtracted from
// expression.
func withoutConstantOffset(info *types.Info, expression ast.Expr) ast.Expr {
	expression = ast.Unparen(expression)
	if binary, _ := expression.(*ast.BinaryExpr);
		binary != nil && (binary.Op == token.ADD || binary.Op == token.SUB) {
		if value := info.Types[ast.Unparen(binary.Y)].Value; value != nil {
			return ast.Unparen(binary.X)
		}
	}
	return expression
}

// withoutByteOffset strips from a byte offset what keeps it one: a constant
// added on either side or subtracted, and the byte length of a string added.
func withoutByteOffset(info *types.Info, expression ast.Expr) ast.Expr {
	expression = withoutConstantOffset(info, expression)
	binary, _ := expression.(*ast.BinaryExpr)
	if binary == nil || binary.Op != token.ADD {
		return expression
	}
	if info.Types[ast.Unparen(binary.X)].Value != nil {
		return ast.Unparen(binary.Y)
	}
	if length, _ := ast.Unparen(binary.Y).(*ast.CallExpr);
		length != nil && len(length.Args) == 1 && isBuiltinNamed(info, length, "len") {
		if basic, _ := info.TypeOf(length.Args[0]).Underlying().(*types.Basic);
			basic != nil && basic.Info() & types.IsString != 0 {
			return ast.Unparen(binary.X)
		}
	}
	return expression
}

// byteOffsetOf returns the string variable s when expression is a byte
// offset into s: a strings Index function of s, or len(s), plus or minus a
// constant or plus the byte length of a string.
func byteOffsetOf(
	info *types.Info,
	singles map[types.Object]ast.Expr,
	expression ast.Expr,
) types.Object {
	expression = resolve(info, singles, withoutByteOffset(info, expression))
	call, _ := withoutByteOffset(info, expression).(*ast.CallExpr)
	if call == nil || len(call.Args) == 0 {
		return nil
	}
	if isBuiltinNamed(info, call, "len") {
		return stringVariable(info, call.Args[0])
	}
	object := restrictionCallObject(info, call)
	for _, name := range byteOffsetFunctions {
		if exactPackageFunction(object, "strings", name) {
			return stringVariable(info, call.Args[0])
		}
	}
	return nil
}

// runeCountOf returns the string variable s when expression counts the
// characters of s: utf8.RuneCountInString(s), len([]rune(s)), or the length
// of a rune slice converted from s, and s is not written between the count
// and expression.
func runeCountOf(
	info *types.Info,
	singles map[types.Object]ast.Expr,
	writes map[types.Object][]token.Pos,
	expression ast.Expr,
) types.Object {
	use := expression.Pos()
	expression = resolve(info, singles, withoutConstantOffset(info, expression))
	call, _ := withoutConstantOffset(info, expression).(*ast.CallExpr)
	if call == nil || len(call.Args) != 1 {
		return nil
	}
	source := runeCountSource(info, singles, call)
	for _, position := range writes[source] {
		if position > call.Pos() && position < use {
			return nil
		}
	}
	return source
}

// runeCountSource returns the string variable whose characters call counts.
func runeCountSource(
	info *types.Info,
	singles map[types.Object]ast.Expr,
	call *ast.CallExpr,
) types.Object {
	if exactPackageFunction(
		restrictionCallObject(info, call),
		"unicode/utf8",
		"RuneCountInString",
	) {
		return stringVariable(info, call.Args[0])
	}
	if isBuiltinNamed(info, call, "len") {
		return runeSliceSource(info, singles, call.Args[0])
	}
	return nil
}
