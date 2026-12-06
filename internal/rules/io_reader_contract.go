package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"slices"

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

const ioReaderReadLimitation = "A read is a call of a method named Read that takes one []byte and returns an int and an error, on any type; the Read method of math/rand and math/rand/v2 generators and of crypto/rand.Reader, which always fill the buffer, is not checked. Only function declarations and the function literals inside them are checked, within one function."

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
		metadata.Documentation = "io.Reader.Read may return n > 0 bytes together with a non-nil error, such as io.EOF at the end of a stream. The io package says callers should always process the n > 0 bytes returned before considering the error. Code that returns or continues on the error first drops the last chunk of every stream whose reader returns data with io.EOF. The rule checks reads through an interface or a type parameter, which can meet any reader. Use buf[:n] before checking the error, or use io.ReadAll or io.ReadFull."
		metadata.KnownLimitations = append(
			[]string{
				"Only a Read whose receiver has an interface or type parameter as its static type is checked; a concrete reader such as *os.File, *bytes.Buffer, *bytes.Reader, *strings.Reader or *net.TCPConn is not, even where it can return data together with an error.",
				"After n, err := r.Read(buf) or the = form, the statements that follow in the same list are scanned until one uses n or the buffer, or assigns err again. The first if statement whose condition reads err and neither n nor the buffer, and whose body uses neither and ends in a return, continue, goto, or panic, is reported; a break is not, because code after the loop or switch can still use the bytes. A condition that is an && chain holding both err != nil and err != io.EOF or !errors.Is(err, io.EOF) is taken only on a real read failure, where giving up the bytes is a decision, and is skipped; a bare err != io.EOF is still reported. A switch on the error, and an error checked in another function, are not seen.",
				"Many readers behind an interface never return data together with an error other than io.EOF; a check of err != nil before the data is still reported, because the io contract allows it for any reader.",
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
			"bufio.NewReader, NewReaderSize and NewScanner are reported inside the body of a for or range loop when the reader argument is a variable or field chain that the loop does not change, or a package-level variable such as os.Stdin. The loop changes it by declaring, assigning or taking the address of its root, by a Seek or Reset call on it, by a pointer-receiver method of a struct that holds the reader as a field, such as a reconnecting c.dial(), or by passing a pointer rooted at it to a call. Other calls, such as conn.Write, SetReadDeadline or fmt.Fprintf(conn, ...), are not changes. A reader built by a call in the argument, such as strings.NewReader(line), is fresh on every iteration and not reported.",
			"A package-level reader such as os.Stdin is taken as unchanged without looking at the loop, so os.Stdin.Seek before bufio.NewScanner(os.Stdin) is still reported. NewReaderSize of a *bufio.Reader is skipped for any size, although a size larger than the reader's buffer wraps it and can lose data.",
			"NewReader and NewReaderSize of an argument whose static type is *bufio.Reader are not reported, because they return a large enough reader unchanged; nor is a constructor assigned under if x == nil { x = ... } to a variable declared outside the loop, which runs once.",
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
		!ok ||
			count.Kind() != types.Int ||
			!types.Identical(
				signature.Results().At(1).Type(),
				types.Universe.Lookup("error").Type(),
			) {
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
				if !isRead ||
					buffer == nil ||
					count == nil ||
					failure == nil ||
					!dynamicReader(info, call) {
					continue
				}
				if check := errorFirst(
					info,
					list[index + 1:],
					count,
					buffer,
					failure,
				);
					check != nil && !slices.Contains(found, check) {
					found = append(found, check)
				}
			}
			return true
		},
	)
	return found
}

// dynamicReader reports whether the receiver of the Read call has an
// interface or type parameter as its static type. A concrete reader such as
// *os.File, *bytes.Reader, *strings.Reader or a net connection documents
// whether it returns data together with an error, so only a Read through
// an interface can meet any reader.
func dynamicReader(info *types.Info, call *ast.CallExpr) bool {
	receiver := info.TypeOf(ast.Unparen(call.Fun).(*ast.SelectorExpr).X)
	if _, parameter := types.Unalias(receiver).(*types.TypeParam); parameter {
		return true
	}
	return types.IsInterface(receiver)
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
		if assigns(info, statement, failure) {
			// A new error replaces the Read error before any check.
			return nil
		}
		data := readerMentions(info, statement, count) ||
			readerMentions(info, statement, buffer)
		conditional, ok := statement.(*ast.IfStmt)
		if !ok ||
			conditional.Init != nil ||
			!readerMentions(info, conditional.Cond, failure) {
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
		if readerMentions(info, conditional.Cond, count) ||
			readerMentions(info, conditional.Cond, buffer) ||
			readerMentions(info, conditional.Body, count) ||
			readerMentions(info, conditional.Body, buffer) ||
			!leavesFunctionOrIteration(conditional.Body) {
			return nil
		}
		return conditional
	}
	return nil
}

// excludesEndOfFile reports whether condition is an && chain that holds
// failure != nil and also failure != io.EOF or !errors.Is(failure,
// io.EOF), so it is true only for a real read failure. A bare
// failure != io.EOF is still true for a nil error and stays reported.
func excludesEndOfFile(info *types.Info, condition ast.Expr, failure types.Object) bool {
	var operands []ast.Expr
	var flatten func(ast.Expr)
	flatten = func(expression ast.Expr) {
		expression = ast.Unparen(expression)
		if binary, ok := expression.(*ast.BinaryExpr); ok && binary.Op == token.LAND {
			flatten(binary.X)
			flatten(binary.Y)
			return
		}
		operands = append(operands, expression)
	}
	flatten(condition)
	failed, excluded := false, false
	for _, operand := range operands {
		failed = failed || comparesWith(info, operand, failure, token.NEQ, nilValue)
		excluded = excluded ||
			comparesWith(info, operand, failure, token.NEQ, endOfFile) ||
			negatedEndOfFileMatch(info, operand, failure)
	}
	return failed && excluded
}

// comparesWith reports whether expression is failure compared by operator
// with an operand that other accepts, in either order.
func comparesWith(
	info *types.Info,
	expression ast.Expr,
	failure types.Object,
	operator token.Token,
	other func(*types.Info, ast.Expr) bool,
) bool {
	binary, ok := expression.(*ast.BinaryExpr)
	return ok &&
		binary.Op == operator &&
		(namesObject(info, binary.X, failure) && other(info, binary.Y) ||
			namesObject(info, binary.Y, failure) && other(info, binary.X))
}

// negatedEndOfFileMatch reports whether expression is
// !errors.Is(failure, io.EOF).
func negatedEndOfFileMatch(info *types.Info, expression ast.Expr, failure types.Object) bool {
	negation, ok := expression.(*ast.UnaryExpr)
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

// nilValue reports whether expression is the predeclared nil.
func nilValue(info *types.Info, expression ast.Expr) bool {
	return info.Types[ast.Unparen(expression)].IsNil()
}

// assigns reports whether statement assigns object directly.
func assigns(info *types.Info, statement ast.Stmt, object types.Object) bool {
	assignment, ok := statement.(*ast.AssignStmt)
	if !ok {
		return false
	}
	for _, target := range assignment.Lhs {
		if namesObject(info, target, object) {
			return true
		}
	}
	return false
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

// leavesFunctionOrIteration reports whether block ends in a return,
// continue, goto or panic. A break leaves only the loop or switch, and the
// code after it can still use the bytes.
func leavesFunctionOrIteration(block *ast.BlockStmt) bool {
	if len(block.List) == 0 {
		return false
	}
	switch last := block.List[len(block.List) - 1].(type) {
	case *ast.ReturnStmt:
		return true
	case *ast.BranchStmt:
		return last.Tok == token.CONTINUE || last.Tok == token.GOTO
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

func readerMentions(info *types.Info, node ast.Node, object types.Object) bool {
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
}

// bufioReadersInLoops returns the bufio constructor calls inside a loop
// body whose reader argument the loop does not change.
func bufioReadersInLoops(info *types.Info, body *ast.BlockStmt) []ast.Node {
	found := make([]ast.Node, 0)
	lazy := lazyInitializations(body)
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
			loop := loops[len(loops) - 1]
			if target := lazy[current]; target != nil {
				// A variable declared outside the loop is initialized once,
				// however often the loop runs.
				if declared := info.Uses[target];
					declared.Pos() < loop.Pos() ||
						declared.Pos() >= loop.End() {
					return true
				}
			}
			if alreadyBuffered(info, function, current.Args[0]) {
				return true
			}
			if loopInvariantReader(info, current, loop) {
				found = append(found, current)
			}
		}
		return true
	}
	ast.Inspect(body, visit)
	return found
}

// lazyInitializations returns the calls assigned to a variable inside
// if x == nil { x = call }, with the variable they initialize.
func lazyInitializations(body *ast.BlockStmt) map[*ast.CallExpr]*ast.Ident {
	lazy := make(map[*ast.CallExpr]*ast.Ident)
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			guard, ok := node.(*ast.IfStmt)
			if !ok {
				return true
			}
			comparison, ok := ast.Unparen(guard.Cond).(*ast.BinaryExpr)
			if !ok || comparison.Op != token.EQL {
				return true
			}
			guarded, ok := ast.Unparen(comparison.X).(*ast.Ident)
			if literal, isIdent := ast.Unparen(comparison.Y).(*ast.Ident);
				!ok || !isIdent || literal.Name != "nil" {
				return true
			}
			for _, statement := range guard.Body.List {
				assignment, ok := statement.(*ast.AssignStmt)
				if !ok ||
					assignment.Tok != token.ASSIGN ||
					len(assignment.Lhs) != 1 ||
					len(assignment.Rhs) != 1 {
					continue
				}
				target, ok := ast.Unparen(assignment.Lhs[0]).(*ast.Ident)
				call, isCall := ast.Unparen(assignment.Rhs[0]).(*ast.CallExpr)
				if ok && isCall && target.Name == guarded.Name {
					lazy[call] = target
				}
			}
			return true
		},
	)
	return lazy
}

// alreadyBuffered reports whether function is bufio.NewReader or
// NewReaderSize and its argument is statically a *bufio.Reader, which they
// return unchanged when it is large enough, so no bytes are lost.
func alreadyBuffered(info *types.Info, function *types.Func, argument ast.Expr) bool {
	if function.Name() == "NewScanner" {
		return false
	}
	pointer, ok := types.Unalias(info.TypeOf(argument)).(*types.Pointer)
	if !ok {
		return false
	}
	named, ok := types.Unalias(pointer.Elem()).(*types.Named)
	return ok && named.Obj().Pkg().Path() == "bufio" && named.Obj().Name() == "Reader"
}

// loopInvariantReader reports whether the constructor's reader argument is
// a variable or field chain whose root the loop neither declares, assigns,
// takes the address of, calls a method on, nor passes to another call, any
// of which can replace or move the underlying reader.
func loopInvariantReader(info *types.Info, constructor *ast.CallExpr, loop ast.Node) bool {
	root := chainRoot(constructor.Args[0])
	// A field reached through the root, such as c.conn, can be replaced by
	// a method of the struct.
	_, field := ast.Unparen(constructor.Args[0]).(*ast.SelectorExpr)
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
			case *ast.CallExpr:
				if current == constructor {
					return true
				}
				if selector, ok := ast.Unparen(current.Fun).(*ast.SelectorExpr);
					ok && changingMethod(info, selector, object, field) {
					assigned = true
				}
				for _, argument := range current.Args {
					// A pointer rooted at the reader lets the callee
					// replace it; a value only lets it read or write.
					if base := chainRoot(argument);
						base != nil &&
							info.Uses[base] == object &&
							isPointer(info.TypeOf(argument)) {
						assigned = true
					}
				}
			}
			return !assigned
		},
	)
	return !assigned
}

// changingMethod reports whether a call of selector, whose receiver is
// rooted at object, may change the reader: Seek or Reset on any receiver,
// which moves or replaces what it reads, or a pointer-receiver method when
// the reader is a field reached through a struct root, which may assign
// that field, as a reconnecting dial does. Other methods, such as
// conn.Write or SetReadDeadline, leave the reader in place.
func changingMethod(
	info *types.Info,
	selector *ast.SelectorExpr,
	object types.Object,
	field bool,
) bool {
	base := chainRoot(selector.X)
	if base == nil || info.Uses[base] != object {
		return false
	}
	if selector.Sel.Name == "Seek" || selector.Sel.Name == "Reset" {
		return true
	}
	method, ok := info.Uses[selector.Sel].(*types.Func)
	return ok && field && isPointer(method.Signature().Recv().Type())
}

// isPointer reports whether value is a pointer type.
func isPointer(value types.Type) bool {
	_, ok := types.Unalias(value).(*types.Pointer)
	return ok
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
