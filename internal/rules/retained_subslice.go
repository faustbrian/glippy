package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"

	"golang.org/x/tools/go/types/typeutil"

	"github.com/faustbrian/glippy/internal/source"
)

const retainedSubsliceID = "retained-subslice"

const (
	// retainedSubsliceReadLength is the longest constant-length piece of a
	// whole read that the rule reports.
	retainedSubsliceReadLength = 1024
	// retainedSubsliceMakeSize is the smallest made buffer, in bytes, the
	// rule treats as large.
	retainedSubsliceMakeSize = 1024
	// retainedSubsliceRatio is how many times larger than the piece a made
	// buffer must be.
	retainedSubsliceRatio = 4
)

// retainedSubsliceReads are the functions that return a whole read into a
// new buffer.
var retainedSubsliceReads = map[string]bool{
	"io.ReadAll": true,
	"io/ioutil.ReadAll": true,
	"io/ioutil.ReadFile": true,
	"os.ReadFile": true,
}

type retainedSubsliceRule struct{}

// NewRetainedSubsliceRule constructs the rule that reports a small piece of
// a large local buffer kept beyond the function, which keeps the whole
// buffer alive.
func NewRetainedSubsliceRule() Rule {
	return retainedSubsliceRule{}
}

func (retainedSubsliceRule) Metadata() Metadata {
	return Metadata{
		ID: retainedSubsliceID,
		Summary: "detects a small piece of a large buffer kept after the function returns",
		Documentation: "Slicing a slice or a string shares its backing memory, so a short piece of a large buffer keeps the whole buffer alive for as long as the piece is reachable. A function that reads a whole file or response and keeps only a few bytes of it, in a field, a map, a package variable or a channel, or by returning them, holds on to the entire read. bytes.Clone, strings.Clone or slices.Clone copies the piece so the buffer can be collected. The rule reports a slice expression of constant length, written as b[i:j] or b[:j] with constant bounds or as b[i:i+n] with a constant n, of a local variable that holds the result of io.ReadAll or os.ReadFile, or their io/ioutil forms, a string conversion of one, or a make of at least 1024 bytes of constant length, when the piece is longer than zero and at most 1024 bytes of a whole read or at most a quarter of the made size, and the piece, or a local variable assigned only from it, is returned, sent on a channel, assigned to a package variable or to a field or map element of a value the function did not create, or is a field or element of a composite literal used that way. A field of a local struct value or an element of a map held in a variable declared in the function dies with the function and does not count; such a map is taken to be the function's own even when it was assigned from elsewhere. The buffer must not escape itself: when the function also keeps the buffer, another slice of it or a local alias of either, by returning, sending, storing, assigning, appending or capturing it, taking an element's address, or returning it as a named result, the buffer's lifetime already matches the piece's.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetPerformance},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		Categories: []Category{CategoryPerformance},
		KnownLimitations: []string{
			"Only pieces of constant length are reported, so a piece cut at an index found at run time, such as b[:bytes.IndexByte(b, '\\n')], is not, although it can be just as small.",
			"A whole read is taken to be large: a constant-length piece of a read that is itself only a few bytes long is reported, though copying it saves nothing.",
			"Calls are not followed: a piece passed to a function that stores it is not reported, and a buffer passed to a function that stores it is taken not to escape, so its piece is still reported although the buffer lives on anyway.",
			"The buffer must be held in a local variable assigned once; a buffer reassigned, for example by append, is not tracked, and a make with a constant capacity but a smaller length is measured by its length.",
			"A local struct or map that holds a piece is not followed when it escapes later, so a piece stored in a local value that the function then returns is not reported.",
			"Test files, generated files and packages with type errors are excluded.",
		},
		Examples: []Example{
			{
				Title: "Copy the piece so the buffer can be collected",
				Incorrect: "data, err := os.ReadFile(path)\nif err != nil {\n\treturn nil, err\n}\nreturn data[:4], nil",
				Correct: "data, err := os.ReadFile(path)\nif err != nil {\n\treturn nil, err\n}\nreturn bytes.Clone(data[:4]), nil",
			},
		},
	}
}

func (retainedSubsliceRule) RunPackage(ctx *PackageContext) ([]PackageFinding, error) {
	if ctx == nil || ctx.Info() == nil || ctx.Sizes() == nil {
		return nil, fmt.Errorf("%s requires package types and sizes", retainedSubsliceID)
	}
	findings := make([]PackageFinding, 0)
	for _, file := range ctx.Files() {
		if !file.Target() || file.Syntax() == nil || isTestFilePath(file.Source().Path()) {
			continue
		}
		var failure error
		ast.Inspect(
			file.Syntax(),
			func(node ast.Node) bool {
				var body *ast.BlockStmt
				var signature *ast.FuncType
				switch function := node.(type) {
				case *ast.FuncDecl:
					body, signature = function.Body, function.Type
				case *ast.FuncLit:
					body, signature = function.Body, function.Type
				}
				if body == nil || failure != nil {
					return failure == nil
				}
				check := retainedSubsliceCheck{
					info: ctx.Info(),
					sizes: ctx.Sizes(),
					body: body,
					signature: signature,
				}
				for _, piece := range check.retainedPieces() {
					range_, err := file.Range(piece.expression)
					if err != nil {
						failure = err
						return false
					}
					findings = append(
						findings,
						PackageFinding{
							File: file,
							Finding: piece.finding(range_),
						},
					)
				}
				return true
			},
		)
		if failure != nil {
			return nil, failure
		}
	}
	return findings, nil
}

// retainedSubsliceCheck finds the retained pieces of one function body. It
// does not look into function literals, which are checked on their own.
type retainedSubsliceCheck struct {
	info *types.Info
	sizes types.Sizes
	body *ast.BlockStmt
	signature *ast.FuncType
}

// largeBuffer is a local variable that holds a whole read or a large make.
type largeBuffer struct {
	variable *types.Var
	// read reports a whole read; otherwise size is the made size in bytes.
	read bool
	size int64
}

// retainedPiece is a constant-length slice of a large buffer that outlives
// the function.
type retainedPiece struct {
	expression *ast.SliceExpr
	buffer largeBuffer
	// bytes is the piece's size.
	bytes int64
	// clone names the function that copies it.
	clone string
}

func (c retainedSubsliceCheck) retainedPieces() []retainedPiece {
	assignments := c.assignmentCounts()
	buffers := c.largeBuffers(assignments)
	if len(buffers) == 0 {
		return nil
	}
	pieces := make(map[*ast.SliceExpr]retainedPiece)
	// pieceVariables maps a local variable assigned once from a piece to
	// that piece.
	pieceVariables := make(map[*types.Var]*ast.SliceExpr)
	c.inspect(
		func(node ast.Node) {
			slice, isSlice := node.(*ast.SliceExpr)
			if !isSlice {
				return
			}
			buffer, found := buffers[c.variableOf(slice.X)]
			if !found {
				return
			}
			length, constantLength := c.pieceLength(slice)
			bytes := length * c.elementSize(slice.X)
			if !constantLength || length == 0 || !pieceIsSmall(buffer, bytes) {
				return
			}
			pieces[slice] = retainedPiece{
				expression: slice,
				buffer: buffer,
				bytes: bytes,
				clone: cloneFunction(c.info.TypeOf(slice)),
			}
		},
	)
	if len(pieces) == 0 {
		return nil
	}
	c.inspect(
		func(node ast.Node) {
			var targets, values []ast.Expr
			switch node := node.(type) {
			case *ast.AssignStmt:
				targets, values = node.Lhs, node.Rhs
			case *ast.ValueSpec:
				for _, name := range node.Names {
					targets = append(targets, name)
				}
				values = node.Values
			}
			if len(targets) != len(values) {
				return
			}
			for index, target := range targets {
				slice, isPiece := ast.Unparen(values[index]).(*ast.SliceExpr)
				if !isPiece || pieces[slice].expression == nil {
					continue
				}
				if variable := c.localVariable(target);
					variable != nil && assignments[variable] == 1 {
					pieceVariables[variable] = slice
				}
			}
		},
	)
	escaping := make(map[*ast.SliceExpr]bool)
	escapedBuffers := c.escapedBuffers(buffers, pieces)
	c.inspectEscapes(
		func(expression ast.Expr) {
			expression = ast.Unparen(expression)
			if slice, isSlice := expression.(*ast.SliceExpr);
				isSlice && pieces[slice].expression != nil {
				escaping[slice] = true
				return
			}
			if slice := pieceVariables[c.variableOf(expression)]; slice != nil {
				escaping[slice] = true
			}
		},
	)
	var retained []retainedPiece
	c.inspect(
		func(node ast.Node) {
			slice, isSlice := node.(*ast.SliceExpr)
			if isSlice &&
				escaping[slice] &&
				!escapedBuffers[pieces[slice].buffer.variable] {
				retained = append(retained, pieces[slice])
			}
		},
	)
	return retained
}

// escapedBuffers returns the buffers whose memory the function keeps by
// other means than a recorded piece: the buffer, a slice of it or a local
// alias of either returned, sent, stored, assigned to anything but a new
// local, appended, held by a composite literal, its address or an element's
// address taken, captured by a function literal, or the buffer or an alias
// of it being a named result. Aliases are followed in the order the
// assignments appear.
func (c retainedSubsliceCheck) escapedBuffers(
	buffers map[*types.Var]largeBuffer,
	pieces map[*ast.SliceExpr]retainedPiece,
) map[*types.Var]bool {
	escaped := make(map[*types.Var]bool)
	isPiece := func(expression ast.Expr) bool {
		slice, isSlice := ast.Unparen(expression).(*ast.SliceExpr)
		return isSlice && pieces[slice].expression != nil
	}
	// aliases maps a local variable assigned the buffer, or a slice of it
	// other than a recorded piece, to the buffer.
	aliases := make(map[*types.Var]*types.Var)
	for variable := range buffers {
		aliases[variable] = variable
	}
	markRoot := func(expression ast.Expr, throughIndex bool) {
		if isPiece(expression) {
			return
		}
		if buffer := aliases[c.bufferRoot(expression, throughIndex)]; buffer != nil {
			escaped[buffer] = true
		}
	}
	mark := func(expression ast.Expr) {
		markRoot(expression, false)
	}
	assign := func(target, value ast.Expr) {
		if isPiece(value) {
			return
		}
		buffer := aliases[c.bufferRoot(value, false)]
		if buffer == nil {
			return
		}
		if variable := c.localVariable(target);
			variable != nil && aliases[variable] == nil {
			aliases[variable] = buffer
			return
		}
		escaped[buffer] = true
	}
	c.inspect(
		func(node ast.Node) {
			switch node := node.(type) {
			case *ast.AssignStmt:
				if len(node.Lhs) != len(node.Rhs) {
					return
				}
				for index := range node.Lhs {
					assign(node.Lhs[index], node.Rhs[index])
				}
			case *ast.ValueSpec:
				if len(node.Names) != len(node.Values) {
					return
				}
				for index := range node.Names {
					assign(node.Names[index], node.Values[index])
				}
			}
		},
	)
	c.inspectEscapes(mark)
	c.inspect(
		func(node ast.Node) {
			switch node := node.(type) {
			case *ast.UnaryExpr:
				if node.Op == token.AND {
					markRoot(node.X, true)
				}
			case *ast.CallExpr:
				if builtin, isBuiltin := typeutil.Callee(
					c.info,
					node,
				).(*types.Builtin);
					isBuiltin && builtin.Name() == "append" {
					for index, argument := range node.Args {
						// append(dst, data...) copies elements; it keeps
						// data only when they hold pointers into it.
						if node.Ellipsis.IsValid() &&
							index == len(node.Args) - 1 &&
							!elementsHoldPointers(
								c.info.TypeOf(argument),
							) {
							continue
						}
						mark(argument)
					}
				}
			}
		},
	)
	ast.Inspect(
		c.body,
		func(node ast.Node) bool {
			literal, isLiteral := node.(*ast.FuncLit)
			if !isLiteral {
				return true
			}
			for variable, buffer := range aliases {
				if usesObject(c.info, literal, variable) {
					escaped[buffer] = true
				}
			}
			return false
		},
	)
	if c.signature != nil && c.signature.Results != nil {
		for _, field := range c.signature.Results.List {
			for _, name := range field.Names {
				variable, _ := c.info.Defs[name].(*types.Var)
				if buffer := aliases[variable]; variable != nil && buffer != nil {
					escaped[buffer] = true
				}
			}
		}
	}
	return escaped
}

// bufferRoot returns the variable at the root of a chain of slice and
// parenthesised expressions, as data in data[4:]. With throughIndex it also
// follows index expressions, as data in &data[0]; without it an element
// such as data[0] is a copied value, not the buffer.
func (c retainedSubsliceCheck) bufferRoot(expression ast.Expr, throughIndex bool) *types.Var {
	for {
		switch current := ast.Unparen(expression).(type) {
		case *ast.Ident:
			variable, _ := c.info.Uses[current].(*types.Var)
			return variable
		case *ast.SliceExpr:
			expression = current.X
		case *ast.IndexExpr:
			if !throughIndex {
				return nil
			}
			expression = current.X
		default:
			return nil
		}
	}
}

// elementsHoldPointers reports whether the elements of a slice or string
// type can point into other memory.
func elementsHoldPointers(type_ types.Type) bool {
	if type_ == nil {
		return true
	}
	slice, isSlice := type_.Underlying().(*types.Slice)
	if !isSlice {
		_, isBasic := type_.Underlying().(*types.Basic)
		return !isBasic
	}
	_, basic := slice.Elem().Underlying().(*types.Basic)
	return !basic || slice.Elem().Underlying().(*types.Basic).Info() & types.IsString != 0
}

// inspect visits every node of the body outside function literals.
func (c retainedSubsliceCheck) inspect(visit func(ast.Node)) {
	ast.Inspect(
		c.body,
		func(node ast.Node) bool {
			if _, isLiteral := node.(*ast.FuncLit); isLiteral {
				return false
			}
			if node != nil {
				visit(node)
			}
			return true
		},
	)
}

// inspectEscapes calls escape with every expression whose value outlives the
// function: returned, sent, stored in a field, map element or package
// variable, or held by a composite literal that is.
func (c retainedSubsliceCheck) inspectEscapes(escape func(ast.Expr)) {
	var value func(ast.Expr)
	value = func(expression ast.Expr) {
		expression = ast.Unparen(expression)
		if unary, isUnary := expression.(*ast.UnaryExpr); isUnary && unary.Op == token.AND {
			expression = ast.Unparen(unary.X)
		}
		literal, isLiteral := expression.(*ast.CompositeLit)
		if !isLiteral {
			escape(expression)
			return
		}
		for _, element := range literal.Elts {
			if pair, isPair := element.(*ast.KeyValueExpr); isPair {
				value(pair.Value)
				continue
			}
			value(element)
		}
	}
	c.inspect(
		func(node ast.Node) {
			switch node := node.(type) {
			case *ast.ReturnStmt:
				for _, result := range node.Results {
					value(result)
				}
			case *ast.SendStmt:
				value(node.Value)
			case *ast.AssignStmt:
				if len(node.Lhs) != len(node.Rhs) {
					return
				}
				for index, target := range node.Lhs {
					if c.outlivesFunction(target) {
						value(node.Rhs[index])
					}
				}
			}
		},
	)
}

// outlivesFunction reports whether an assignment target outlives the
// function: a package variable, or a field or map element reached through a
// pointer, a parameter, a package variable or another value the function
// did not create. A field of a local struct value or an element of a map
// held in a variable declared in the function is short-lived unless the
// local escapes, which the rule does not follow.
func (c retainedSubsliceCheck) outlivesFunction(target ast.Expr) bool {
	switch target := ast.Unparen(target).(type) {
	case *ast.SelectorExpr:
		selection := c.info.Selections[target]
		if selection == nil {
			variable, _ := c.info.Uses[target.Sel].(*types.Var)
			return variable != nil && isPackageVariable(variable)
		}
		if selection.Kind() != types.FieldVal {
			return false
		}
		if selection.Indirect() {
			return true
		}
		if _, pointer := c.info.TypeOf(target.X).Underlying().(*types.Pointer); pointer {
			return true
		}
		return !c.ownedLocal(target.X)
	case *ast.IndexExpr:
		if _, isMap := c.info.TypeOf(target.X).Underlying().(*types.Map); !isMap {
			return false
		}
		return !c.ownedLocal(target.X)
	case *ast.Ident:
		variable, _ := c.info.Uses[target].(*types.Var)
		return variable != nil && isPackageVariable(variable)
	}
	return false
}

// ownedLocal reports whether an expression is a variable declared in the
// function body, or a field of one reached without a pointer, so that its
// storage belongs to this call.
func (c retainedSubsliceCheck) ownedLocal(expression ast.Expr) bool {
	for {
		switch current := ast.Unparen(expression).(type) {
		case *ast.Ident:
			variable, _ := c.info.Uses[current].(*types.Var)
			return variable != nil &&
				variable.Pos() >= c.body.Pos() &&
				variable.Pos() < c.body.End()
		case *ast.SelectorExpr:
			selection := c.info.Selections[current]
			if selection == nil ||
				selection.Kind() != types.FieldVal ||
				selection.Indirect() {
				return false
			}
			if _, pointer := c.info.TypeOf(current.X).Underlying().(*types.Pointer);
				pointer {
				return false
			}
			expression = current.X
		default:
			return false
		}
	}
}

// assignmentCounts counts the definitions and assignments of each local
// variable of the body, and counts a variable whose address is taken as
// assigned again.
func (c retainedSubsliceCheck) assignmentCounts() map[*types.Var]int {
	counts := make(map[*types.Var]int)
	count := func(target ast.Expr) {
		if variable := c.localVariable(target); variable != nil {
			counts[variable]++
		}
	}
	c.inspect(
		func(node ast.Node) {
			switch node := node.(type) {
			case *ast.AssignStmt:
				for _, target := range node.Lhs {
					count(target)
				}
			case *ast.ValueSpec:
				for _, name := range node.Names {
					count(name)
				}
			case *ast.RangeStmt:
				if node.Key != nil {
					count(node.Key)
				}
				if node.Value != nil {
					count(node.Value)
				}
			case *ast.IncDecStmt:
				count(node.X)
			case *ast.UnaryExpr:
				if node.Op == token.AND {
					count(node.X)
				}
			}
		},
	)
	return counts
}

// localVariable returns the function-local variable an identifier defines or
// uses.
func (c retainedSubsliceCheck) localVariable(expression ast.Expr) *types.Var {
	identifier, isIdentifier := ast.Unparen(expression).(*ast.Ident)
	if !isIdentifier || identifier.Name == "_" {
		return nil
	}
	variable, _ := c.info.ObjectOf(identifier).(*types.Var)
	if variable == nil || variable.IsField() || isPackageVariable(variable) {
		return nil
	}
	return variable
}

// variableOf returns the local variable an expression names.
func (c retainedSubsliceCheck) variableOf(expression ast.Expr) *types.Var {
	identifier, isIdentifier := ast.Unparen(expression).(*ast.Ident)
	if !isIdentifier {
		return nil
	}
	variable, _ := c.info.Uses[identifier].(*types.Var)
	return variable
}

// largeBuffers returns the local variables assigned once from a whole read,
// a string conversion of one, or a large make.
func (c retainedSubsliceCheck) largeBuffers(
	assignments map[*types.Var]int,
) map[*types.Var]largeBuffer {
	buffers := make(map[*types.Var]largeBuffer)
	define := func(name ast.Expr, value ast.Expr, first bool) {
		variable := c.localVariable(name)
		if variable == nil || assignments[variable] != 1 {
			return
		}
		if buffer, found := c.bufferSource(value, first, buffers); found {
			buffer.variable = variable
			buffers[variable] = buffer
		}
	}
	c.inspect(
		func(node ast.Node) {
			switch node := node.(type) {
			case *ast.AssignStmt:
				if len(node.Rhs) == 1 && len(node.Lhs) >= 1 {
					define(node.Lhs[0], node.Rhs[0], true)
					return
				}
				if len(node.Lhs) == len(node.Rhs) {
					for index := range node.Lhs {
						define(node.Lhs[index], node.Rhs[index], true)
					}
				}
			case *ast.ValueSpec:
				if len(node.Values) == 1 && len(node.Names) >= 1 {
					define(node.Names[0], node.Values[0], true)
					return
				}
				if len(node.Names) == len(node.Values) {
					for index := range node.Names {
						define(node.Names[index], node.Values[index], true)
					}
				}
			}
		},
	)
	return buffers
}

// bufferSource reports whether a value is a whole read, a string conversion
// of a known buffer, or a large make. first says whether the variable takes
// the value's first result, as data does in data, err := os.ReadFile(path).
func (c retainedSubsliceCheck) bufferSource(
	value ast.Expr,
	first bool,
	buffers map[*types.Var]largeBuffer,
) (largeBuffer, bool) {
	call, isCall := ast.Unparen(value).(*ast.CallExpr)
	if !isCall || !first {
		return largeBuffer{}, false
	}
	if c.info.Types[call.Fun].IsType() {
		if basic, isBasic := c.info.TypeOf(call).Underlying().(*types.Basic);
			!isBasic || basic.Info() & types.IsString == 0 || len(call.Args) != 1 {
			return largeBuffer{}, false
		}
		buffer, found := buffers[c.variableOf(call.Args[0])]
		return buffer, found
	}
	switch callee := typeutil.Callee(c.info, call).(type) {
	case *types.Func:
		if callee.Pkg() != nil &&
			callee.Signature().Recv() == nil &&
			retainedSubsliceReads[callee.Pkg().Path() + "." + callee.Name()] {
			return largeBuffer{read: true}, true
		}
	case *types.Builtin:
		if callee.Name() != "make" || len(call.Args) < 2 {
			return largeBuffer{}, false
		}
		slice, isSlice := c.info.TypeOf(call).Underlying().(*types.Slice)
		if !isSlice {
			return largeBuffer{}, false
		}
		if atomicSizeDependsOnTypeParameter(slice.Elem()) {
			return largeBuffer{}, false
		}
		count, constantCount := constantInteger(c.info, call.Args[1])
		if !constantCount {
			return largeBuffer{}, false
		}
		size := count * c.sizes.Sizeof(slice.Elem())
		if size >= retainedSubsliceMakeSize {
			return largeBuffer{size: size}, true
		}
	}
	return largeBuffer{}, false
}

// pieceLength returns the constant length of a slice expression: both bounds
// constant, a constant high bound from zero, or a high bound that is the low
// bound plus a constant. A three-index slice is measured the same way.
func (c retainedSubsliceCheck) pieceLength(slice *ast.SliceExpr) (int64, bool) {
	if slice.High == nil {
		return 0, false
	}
	var low int64
	if slice.Low != nil {
		value, constantLow := constantInteger(c.info, slice.Low)
		if !constantLow {
			return c.offsetLength(slice.Low, slice.High)
		}
		low = value
	}
	high, constantHigh := constantInteger(c.info, slice.High)
	if !constantHigh || high < low {
		return 0, false
	}
	return high - low, true
}

// offsetLength returns n when high is low + n or n + low for a constant n.
func (c retainedSubsliceCheck) offsetLength(low, high ast.Expr) (int64, bool) {
	sum, isSum := ast.Unparen(high).(*ast.BinaryExpr)
	if !isSum || sum.Op != token.ADD {
		return 0, false
	}
	sameAsLow := func(expression ast.Expr) bool {
		left, isLeft := ast.Unparen(expression).(*ast.Ident)
		right, isRight := ast.Unparen(low).(*ast.Ident)
		return isLeft &&
			isRight &&
			c.info.Uses[left] != nil &&
			c.info.Uses[left] == c.info.Uses[right]
	}
	for _, pair := range [][2]ast.Expr{{sum.X, sum.Y}, {sum.Y, sum.X}} {
		if sameAsLow(pair[0]) {
			if length, constantLength := constantInteger(c.info, pair[1]);
				constantLength && length >= 0 {
				return length, true
			}
		}
	}
	return 0, false
}

// elementSize returns the size in bytes of one element of a sliced buffer.
func (c retainedSubsliceCheck) elementSize(buffer ast.Expr) int64 {
	if slice, isSlice := c.info.TypeOf(buffer).Underlying().(*types.Slice); isSlice {
		return c.sizes.Sizeof(slice.Elem())
	}
	return 1
}

// pieceIsSmall reports whether a piece of the given size is small next to
// its buffer: at most retainedSubsliceReadLength bytes of a whole read, or at
// most a retainedSubsliceRatio part of a made buffer.
func pieceIsSmall(buffer largeBuffer, bytes int64) bool {
	if buffer.read {
		return bytes <= retainedSubsliceReadLength
	}
	return bytes * retainedSubsliceRatio <= buffer.size
}

func (p retainedPiece) finding(range_ source.Range) Finding {
	whole := "the whole read"
	if !p.buffer.read {
		whole = fmt.Sprintf("all %d bytes of the buffer", p.buffer.size)
	}
	return Finding{
		MessageKey: retainedSubsliceID,
		Message: fmt.Sprintf(
			"this %d-byte piece outlives the function and keeps %s alive",
			p.bytes,
			whole,
		),
		Range: range_,
		Help: "copy it with " + p.clone + " so the buffer can be collected",
	}
}

// cloneFunction names the function that copies a piece of the type.
func cloneFunction(type_ types.Type) string {
	switch type_ := type_.Underlying().(type) {
	case *types.Basic:
		return "strings.Clone"
	case *types.Slice:
		if types.Identical(type_.Elem(), types.Typ[types.Byte]) {
			return "bytes.Clone"
		}
	}
	return "slices.Clone"
}
