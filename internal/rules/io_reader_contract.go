package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"

	"golang.org/x/tools/go/types/typeutil"
)

// ioReaderRule selects one of the io.Reader contract rules.
type ioReaderRule int

const (
	ioReaderPartialRead ioReaderRule = iota
	ioReaderErrorBeforeData
	ioReaderBufioInLoop
)

// NewPartialReadRule constructs the rule for a Read whose byte count is
// dropped while its buffer is read afterwards.
func NewPartialReadRule() Rule {
	return ioReaderPartialRead
}

// NewReadErrorBeforeDataRule constructs the rule for a Read whose error is
// acted on before the bytes it returned are used.
func NewReadErrorBeforeDataRule() Rule {
	return ioReaderErrorBeforeData
}

// NewBufioReaderInLoopRule constructs the rule for a bufio reader or
// scanner created on every iteration over the same underlying reader.
func NewBufioReaderInLoopRule() Rule {
	return ioReaderBufioInLoop
}

const ioReaderReadLimitation = "A read is a call of a method named Read that takes one []byte and returns (int, error), on any type; the Read method of math/rand and math/rand/v2 generators and of crypto/rand.Reader, which always fill the buffer, is not checked. Only function declarations and the function literals inside them are checked, within one function."

func (rule ioReaderRule) Metadata() Metadata {
	metadata := Metadata{
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFuncDecl},
		Categories: []Category{CategoryCorrectness, CategorySuspicious},
	}
	shared := []string{
		"Test files are not reported.",
		"Generated files and packages with type errors are excluded.",
	}
	switch rule {
	case ioReaderPartialRead:
		metadata.ID = "partial-read"
		metadata.Summary = "detects a Read whose byte count is dropped while its buffer is used afterwards"
		metadata.Documentation = "io.Reader.Read may return fewer bytes than the buffer holds, even when more data is coming: a network connection or pipe returns what has arrived. Code that drops the byte count and then reads the buffer treats stale or zero bytes as data, which works on files and in tests and corrupts messages on a network. Use io.ReadFull when the whole buffer is needed, or use buf[:n]."
		metadata.KnownLimitations = append(
			[]string{
				"A read is reported when its byte count is discarded or assigned to the blank identifier, and the buffer variable is used after the call in the same function. A buffer passed through a field, a slice of another slice, or a helper is not followed.",
				ioReaderReadLimitation,
			},
			shared...,
		)
		metadata.Examples = []Example{
			{
				Title: "Read the whole header",
				Incorrect: "header := make([]byte, 8)\nif _, err := conn.Read(header); err != nil {\n\treturn err\n}\nsize := binary.BigEndian.Uint64(header)",
				Correct: "header := make([]byte, 8)\nif _, err := io.ReadFull(conn, header); err != nil {\n\treturn err\n}\nsize := binary.BigEndian.Uint64(header)",
			},
		}
	case ioReaderErrorBeforeData:
		metadata.ID = "read-error-before-data"
		metadata.Summary = "detects a Read whose error is acted on before the bytes it returned are used"
		metadata.Documentation = "io.Reader.Read may return n > 0 bytes together with a non-nil error, such as io.EOF at the end of a stream. The io package says callers should always process the n > 0 bytes returned before considering the error. Code that returns, breaks, or continues on the error first drops the last chunk of every stream whose reader returns data with io.EOF. Use buf[:n] before checking the error, or use io.ReadAll or io.ReadFull."
		metadata.KnownLimitations = append(
			[]string{
				"After n, err := r.Read(buf) or the = form, the statements that follow in the same list are scanned until one uses n or the buffer. The first if statement whose condition reads err and neither n nor the buffer, and whose body uses neither and ends in a return, break, continue, goto, or panic, is reported. A condition joined by && with err != io.EOF or !errors.Is(err, io.EOF) is taken only on a real read failure, where giving up the bytes is a decision, and is skipped. A switch on the error, and an error checked in another function, are not seen.",
				"Many readers never return data together with an error other than io.EOF; a check of err != nil before the data is still reported, because the io contract allows it for any reader.",
				ioReaderReadLimitation,
			},
			shared...,
		)
		metadata.Examples = []Example{
			{
				Title: "Use the bytes before the error",
				Incorrect: "n, err := r.Read(buf)\nif err != nil {\n\treturn err\n}\nout.Write(buf[:n])",
				Correct: "n, err := r.Read(buf)\nout.Write(buf[:n])\nif err != nil {\n\treturn err\n}",
			},
		}
	case ioReaderBufioInLoop:
		metadata.ID = "bufio-reader-in-loop"
		metadata.Summary = "detects a bufio reader or scanner created on every iteration over the same reader"
		metadata.Documentation = "bufio.NewReader and bufio.NewScanner read ahead from the underlying reader into their own buffer. Creating a new one on every iteration of a loop over the same reader throws the buffered bytes away with the old one, so the next iteration starts after data that was read but never returned: lines and messages go missing depending on how the bytes arrived. Create the bufio reader or scanner once, before the loop."
		metadata.KnownLimitations = []string{
			"bufio.NewReader, NewReaderSize, NewScanner, and NewReadWriter are reported inside the body of a for or range loop when the reader argument is a variable or field chain that the loop neither declares nor assigns, or a package-level variable such as os.Stdin. A reader built by a call in the argument, such as strings.NewReader(line), is fresh on every iteration and not reported.",
			"A loop that runs once, or that leaves right after the first read, is still reported.",
			"Only function declarations and the function literals inside them are checked; a loop inside a function literal is checked against that literal.",
			"Test files are not reported.",
			"Generated files and packages with type errors are excluded.",
		}
		metadata.Examples = []Example{
			{
				Title: "Create the reader once",
				Incorrect: "for {\n\tline, err := bufio.NewReader(conn).ReadString('\\n')\n\t// ...\n}",
				Correct: "reader := bufio.NewReader(conn)\nfor {\n\tline, err := reader.ReadString('\\n')\n\t// ...\n}",
			},
		}
	}
	return metadata
}

func (rule ioReaderRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	declaration, ok := node.(*ast.FuncDecl)
	if !ok || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"%s requires a function declaration and type information",
			rule.Metadata().ID,
		)
	}
	if declaration.Body == nil || isTestSourceFile(ctx) {
		return nil, nil
	}
	info := ctx.Info()
	var at []ast.Node
	switch rule {
	case ioReaderPartialRead:
		at = partialReads(info, declaration.Body)
	case ioReaderErrorBeforeData:
		at = readErrorsBeforeData(info, declaration.Body)
	case ioReaderBufioInLoop:
		at = bufioReadersInLoops(info, declaration.Body)
	}
	findings := make([]Finding, 0, len(at))
	for _, node := range at {
		range_, err := ctx.Range(node)
		if err != nil {
			return nil, err
		}
		finding := Finding{Range: range_}
		switch rule {
		case ioReaderPartialRead:
			finding.MessageKey = "partial-read"
			finding.Message = "the byte count of this Read is dropped, but the buffer is used afterwards as if it were full"
			finding.Help = "use io.ReadFull when the whole buffer is needed, or use only buf[:n]"
		case ioReaderErrorBeforeData:
			finding.MessageKey = "read-error-before-data"
			finding.Message = "the Read error is acted on before the bytes returned with it are used"
			finding.Help = "process buf[:n] before checking the error"
		case ioReaderBufioInLoop:
			finding.MessageKey = "bufio-reader-in-loop"
			finding.Message = "a new bufio reader over the same reader is created on every iteration, so bytes it read ahead are lost"
			finding.Help = "create the bufio reader or scanner once, before the loop"
		}
		findings = append(findings, finding)
	}
	return findings, nil
}

// readCall reports whether call invokes a method Read([]byte) (int, error)
// that may return fewer bytes than asked for, and returns its buffer
// variable, or nil when the buffer is not a variable or its slice.
func readCall(info *types.Info, call *ast.CallExpr) (bool, *types.Var) {
	selector, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	if !ok || selector.Sel.Name != "Read" || len(call.Args) != 1 {
		return false, nil
	}
	selection := info.Selections[selector]
	if selection == nil || selection.Kind() != types.MethodVal {
		return false, nil
	}
	function := selection.Obj().(*types.Func)
	signature := function.Signature()
	if signature.Params().Len() != 1 || signature.Results().Len() != 2 {
		return false, nil
	}
	slice, ok := signature.Params().At(0).Type().Underlying().(*types.Slice)
	if !ok || !types.Identical(slice.Elem(), types.Typ[types.Byte]) {
		return false, nil
	}
	if count, ok := signature.Results().At(0).Type().(*types.Basic);
		!ok || count.Kind() != types.Int {
		return false, nil
	}
	if fillingReader(info, function, selector.X) {
		return false, nil
	}
	return true, bufferVariable(info, call.Args[0])
}

// fillingReader reports whether a Read always fills its buffer: the
// generators of math/rand and math/rand/v2, and crypto/rand.Reader.
func fillingReader(info *types.Info, function *types.Func, receiver ast.Expr) bool {
	if function.Pkg() != nil {
		switch function.Pkg().Path() {
		case "math/rand", "math/rand/v2":
			return true
		}
	}
	selector, ok := ast.Unparen(receiver).(*ast.SelectorExpr)
	if !ok || selector.Sel.Name != "Reader" {
		return false
	}
	object := info.Uses[selector.Sel]
	return object != nil && object.Pkg() != nil && object.Pkg().Path() == "crypto/rand"
}

// bufferVariable returns the local variable a Read buffer argument names,
// directly or as a slice of it.
func bufferVariable(info *types.Info, argument ast.Expr) *types.Var {
	argument = ast.Unparen(argument)
	if slice, ok := argument.(*ast.SliceExpr); ok {
		argument = ast.Unparen(slice.X)
	}
	identifier, ok := argument.(*ast.Ident)
	if !ok {
		return nil
	}
	variable, _ := info.Uses[identifier].(*types.Var)
	return variable
}

// readsOf returns the identifiers in body that read object, leaving out
// those that are only assigned to.
func readsOf(info *types.Info, body *ast.BlockStmt, object types.Object) []*ast.Ident {
	assigned := map[*ast.Ident]bool{}
	reads := make([]*ast.Ident, 0)
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			switch current := node.(type) {
			case *ast.AssignStmt:
				if current.Tok != token.ADD_ASSIGN &&
					current.Tok != token.SUB_ASSIGN {
					for _, target := range current.Lhs {
						if identifier, ok := ast.Unparen(
							target,
						).(*ast.Ident);
							ok {
							assigned[identifier] = true
						}
					}
				}
			case *ast.Ident:
				if info.Uses[current] == object && !assigned[current] {
					reads = append(reads, current)
				}
			}
			return true
		},
	)
	return reads
}

// partialReads returns the Read calls in body whose byte count is dropped
// while the buffer variable is read after the call.
func partialReads(info *types.Info, body *ast.BlockStmt) []ast.Node {
	found := make([]ast.Node, 0)
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			var call *ast.CallExpr
			dropped := false
			switch statement := node.(type) {
			case *ast.ExprStmt:
				call, _ = ast.Unparen(statement.X).(*ast.CallExpr)
				dropped = true
			case *ast.AssignStmt:
				if len(statement.Rhs) != 1 || len(statement.Lhs) != 2 {
					return true
				}
				call, _ = ast.Unparen(statement.Rhs[0]).(*ast.CallExpr)
				count, ok := ast.Unparen(statement.Lhs[0]).(*ast.Ident)
				dropped = ok && count.Name == "_"
			default:
				return true
			}
			if call == nil || !dropped {
				return true
			}
			isRead, buffer := readCall(info, call)
			if !isRead || buffer == nil {
				return true
			}
			for _, use := range readsOf(info, body, buffer) {
				if use.Pos() > call.End() {
					found = append(found, call)
					break
				}
			}
			return true
		},
	)
	return found
}

// readErrorsBeforeData returns the if statements that act on a Read error
// before the bytes returned with it are used.
func readErrorsBeforeData(info *types.Info, body *ast.BlockStmt) []ast.Node {
	found := make([]ast.Node, 0)
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			var list []ast.Stmt
			switch current := node.(type) {
			case *ast.BlockStmt:
				list = current.List
			case *ast.CaseClause:
				list = current.Body
			case *ast.CommClause:
				list = current.Body
			default:
				return true
			}
			for index, statement := range list {
				assignment, ok := statement.(*ast.AssignStmt)
				if !ok || len(assignment.Lhs) != 2 || len(assignment.Rhs) != 1 {
					continue
				}
				call, ok := ast.Unparen(assignment.Rhs[0]).(*ast.CallExpr)
				if !ok {
					continue
				}
				isRead, buffer := readCall(info, call)
				count := assignedVariable(info, assignment.Lhs[0])
				failure := assignedVariable(info, assignment.Lhs[1])
				if !isRead || buffer == nil || count == nil || failure == nil {
					continue
				}
				if check := errorFirst(
					info,
					list[index + 1:],
					count,
					buffer,
					failure,
				);
					check != nil {
					found = append(found, check)
				}
			}
			return true
		},
	)
	return found
}

func assignedVariable(info *types.Info, target ast.Expr) types.Object {
	identifier, ok := ast.Unparen(target).(*ast.Ident)
	if !ok || identifier.Name == "_" {
		return nil
	}
	return info.ObjectOf(identifier)
}

// errorFirst scans the statements after a Read and returns the first if
// statement that acts on the error before n or the buffer is used, or nil.
func errorFirst(
	info *types.Info,
	following []ast.Stmt,
	count, buffer, failure types.Object,
) ast.Node {
	for _, statement := range following {
		data := mentions(info, statement, count) || mentions(info, statement, buffer)
		conditional, ok := statement.(*ast.IfStmt)
		if !ok || conditional.Init != nil || !mentions(info, conditional.Cond, failure) {
			if data {
				return nil
			}
			continue
		}
		if excludesEndOfFile(info, conditional.Cond, failure) {
			// Only a real read failure takes this branch; giving up the
			// bytes that came with it is a decision, not a lost tail.
			continue
		}
		if mentions(info, conditional.Cond, count) ||
			mentions(info, conditional.Cond, buffer) ||
			mentions(info, conditional.Body, count) ||
			mentions(info, conditional.Body, buffer) ||
			!leavesBlock(conditional.Body) {
			return nil
		}
		return conditional
	}
	return nil
}

// excludesEndOfFile reports whether condition is false whenever failure
// is io.EOF: a && chain with an operand failure != io.EOF or
// !errors.Is(failure, io.EOF).
func excludesEndOfFile(info *types.Info, condition ast.Expr, failure types.Object) bool {
	condition = ast.Unparen(condition)
	if binary, ok := condition.(*ast.BinaryExpr); ok && binary.Op == token.LAND {
		return excludesEndOfFile(info, binary.X, failure) ||
			excludesEndOfFile(info, binary.Y, failure)
	}
	if binary, ok := condition.(*ast.BinaryExpr); ok && binary.Op == token.NEQ {
		return namesObject(info, binary.X, failure) && endOfFile(info, binary.Y) ||
			namesObject(info, binary.Y, failure) && endOfFile(info, binary.X)
	}
	negation, ok := condition.(*ast.UnaryExpr)
	if !ok || negation.Op != token.NOT {
		return false
	}
	call, ok := ast.Unparen(negation.X).(*ast.CallExpr)
	return ok &&
		len(call.Args) == 2 &&
		exactPackageFunction(typeutil.Callee(info, call), "errors", "Is") &&
		namesObject(info, call.Args[0], failure) &&
		endOfFile(info, call.Args[1])
}

// namesObject reports whether expression is an identifier for object.
func namesObject(info *types.Info, expression ast.Expr, object types.Object) bool {
	identifier, ok := ast.Unparen(expression).(*ast.Ident)
	return ok && info.Uses[identifier] == object
}

// endOfFile reports whether expression is io.EOF.
func endOfFile(info *types.Info, expression ast.Expr) bool {
	selector, ok := ast.Unparen(expression).(*ast.SelectorExpr)
	if !ok {
		return false
	}
	variable, ok := info.Uses[selector.Sel].(*types.Var)
	return ok &&
		variable.Pkg() != nil &&
		variable.Pkg().Path() == "io" &&
		variable.Name() == "EOF"
}

// leavesBlock reports whether block ends in a return, break, continue,
// goto, or panic.
func leavesBlock(block *ast.BlockStmt) bool {
	if len(block.List) == 0 {
		return false
	}
	switch last := block.List[len(block.List) - 1].(type) {
	case *ast.ReturnStmt:
		return true
	case *ast.BranchStmt:
		return last.Tok != token.FALLTHROUGH
	case *ast.ExprStmt:
		call, ok := last.X.(*ast.CallExpr)
		if !ok {
			return false
		}
		identifier, ok := ast.Unparen(call.Fun).(*ast.Ident)
		return ok && identifier.Name == "panic"
	}
	return false
}

func mentions(info *types.Info, node ast.Node, object types.Object) bool {
	found := false
	ast.Inspect(
		node,
		func(inner ast.Node) bool {
			if identifier, ok := inner.(*ast.Ident);
				ok && info.Uses[identifier] == object {
				found = true
			}
			return !found
		},
	)
	return found
}

var bufioConstructors = map[string]bool{
	"NewReader": true,
	"NewReaderSize": true,
	"NewScanner": true,
	"NewReadWriter": true,
}

// bufioReadersInLoops returns the bufio constructor calls inside a loop
// body whose reader argument the loop does not change.
func bufioReadersInLoops(info *types.Info, body *ast.BlockStmt) []ast.Node {
	found := make([]ast.Node, 0)
	var loops []ast.Node
	var visit func(ast.Node) bool
	visit = func(node ast.Node) bool {
		switch current := node.(type) {
		case *ast.FuncLit:
			saved := loops
			loops = nil
			ast.Inspect(current.Body, visit)
			loops = saved
			return false
		case *ast.ForStmt, *ast.RangeStmt:
			loops = append(loops, current)
			var loopBody *ast.BlockStmt
			if loop, ok := current.(*ast.ForStmt); ok {
				loopBody = loop.Body
			} else {
				loopBody = current.(*ast.RangeStmt).Body
			}
			ast.Inspect(loopBody, visit)
			loops = loops[:len(loops) - 1]
			return false
		case *ast.CallExpr:
			if len(loops) == 0 || len(current.Args) == 0 {
				return true
			}
			function, _ := typeutil.Callee(info, current).(*types.Func)
			if function == nil ||
				function.Pkg() == nil ||
				function.Pkg().Path() != "bufio" ||
				!bufioConstructors[function.Name()] {
				return true
			}
			if loopInvariantReader(info, current.Args[0], loops[len(loops) - 1]) {
				found = append(found, current)
			}
		}
		return true
	}
	ast.Inspect(body, visit)
	return found
}

// loopInvariantReader reports whether argument is a variable or field
// chain whose root the loop neither declares nor assigns.
func loopInvariantReader(info *types.Info, argument ast.Expr, loop ast.Node) bool {
	root := chainRoot(argument)
	if root == nil {
		return false
	}
	object := info.Uses[root]
	if _, isPackage := object.(*types.PkgName); isPackage {
		return true
	}
	// A reader expression rooted at an identifier names a package or a
	// variable, so only a variable declared inside the loop changes.
	if variable, _ := object.(*types.Var);
		variable == nil || loop.Pos() <= variable.Pos() && variable.Pos() < loop.End() {
		return false
	}
	assigned := false
	ast.Inspect(
		loop,
		func(node ast.Node) bool {
			switch current := node.(type) {
			case *ast.AssignStmt:
				for _, target := range current.Lhs {
					if base := chainRoot(target);
						base != nil && info.ObjectOf(base) == object {
						assigned = true
					}
				}
			case *ast.UnaryExpr:
				if base := chainRoot(current.X);
					current.Op == token.AND &&
						base != nil &&
						info.Uses[base] == object {
					assigned = true
				}
			}
			return !assigned
		},
	)
	return !assigned
}

// chainRoot returns the identifier a variable or field chain starts from,
// or nil for any other expression.
func chainRoot(expression ast.Expr) *ast.Ident {
	for {
		switch current := ast.Unparen(expression).(type) {
		case *ast.Ident:
			return current
		case *ast.SelectorExpr:
			expression = current.X
		case *ast.StarExpr:
			expression = current.X
		default:
			return nil
		}
	}
}
