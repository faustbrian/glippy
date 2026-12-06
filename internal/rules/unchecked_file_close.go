package rules

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"slices"
	"strings"
)

type uncheckedFileCloseRule struct{}

// NewUncheckedFileCloseRule constructs the rule for a discarded Close error
// on an *os.File opened for writing and written to.
func NewUncheckedFileCloseRule() Rule {
	return uncheckedFileCloseRule{}
}

func (uncheckedFileCloseRule) Metadata() Metadata {
	return Metadata{
		ID: "unchecked-file-close",
		Summary: "detects a discarded Close error on a file opened for writing and written to",
		Documentation: "A write to an *os.File can be reported as failed only by Close, for example when a network file system or a full disk refuses data the kernel accepted earlier. defer f.Close(), f.Close() as a statement or _ = f.Close() on a file opened for writing throws that error away, so the function reports success for data that was lost. unchecked-writer-error covers buffered and encoding writers but not *os.File. The rule reports the first such discarded Close of a local *os.File opened by os.Create, os.CreateTemp or os.OpenFile with a constant flag that opens it for writing, when the function also writes to the file, by a Write, WriteString, WriteAt or ReadFrom call or by passing it as an io.Writer-like argument, and never uses the result of a Close or Sync call on it.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFile},
		Categories: []Category{CategoryCorrectness, CategorySuspicious},
		KnownLimitations: []string{
			"Only a local variable assigned directly from os.Create, os.CreateTemp or os.OpenFile is followed, within one top-level function including its function literals; a file returned, stored, assigned to another variable, reassigned after it was opened or whose address is taken is not reported; a variable declared first and opened by f, err = os.Create(path) is followed, because another owner may close it or the variable names more than one file.",
			"os.OpenFile counts only with a constant flag that includes os.O_WRONLY, os.O_RDWR, os.O_APPEND or os.O_CREATE, using the values of the analyzed platform's os package; opening for writing alone is not a write.",
			"A checked Close or Sync anywhere in the function accepts every discarded Close of that file, such as a deferred Close kept as a safety net beside an explicit checked Close, without checking that the checked call runs on every successful return path.",
			"Passing the file to a parameter of an interface type with the io.Writer Write method counts as writing to it; passing it to an *os.File or any other parameter, to a conversion or a builtin, or to a call whose result is returned or stored outside a local variable lets it escape, because the callee may read, lock, keep or close it. So does a local that receives the result of a call the file is passed to, such as sink := newSink(file), when that local is later returned, stored or copied.",
			"A discarded Close in the body of if err != nil or the else of if err == nil, for any error-typed expression, is on a failing path and is not reported, nor is one in the body or else block of another if statement, or in a case, when a later statement there returns a non-nil last result from a function whose last result is an error, or calls panic, os.Exit or a log Fatal or Panic function; a file opened at a constant path under /dev/, such as /dev/stderr, which buffers nothing for Close to lose, is not followed.",
			"Test files are not checked, because tests write scratch files whose loss the test itself reveals.",
			"No fix is offered, because returning the Close error from a deferred call needs a named result or a different structure.",
		},
		Examples: []Example{
			{
				Title: "Return the Close error of a written file",
				Incorrect: "file, err := os.Create(path)\nif err != nil {\n\treturn err\n}\ndefer file.Close()\n_, err = file.Write(data)\nreturn err",
				Correct: "file, err := os.Create(path)\nif err != nil {\n\treturn err\n}\nif _, err := file.Write(data); err != nil {\n\tfile.Close()\n\treturn err\n}\nreturn file.Close()",
			},
		},
	}
}

// writableFile is what the rule learns about one local *os.File.
type writableFile struct {
	written bool
	escaped bool
	// opened records that an assignment to an already declared variable
	// opened the file, which a second such assignment would replace.
	opened bool
	checked bool
	discarded *ast.CallExpr
}

func (uncheckedFileCloseRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	if ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf("unchecked-file-close requires type information")
	}
	file, _ := node.(*ast.File)
	if file == nil {
		return nil, fmt.Errorf("unchecked-file-close requires a file")
	}
	if strings.HasSuffix(ctx.File().Path(), "_test.go") {
		return nil, nil
	}
	info := ctx.Info()
	findings := make([]Finding, 0)
	for _, declaration := range file.Decls {
		function, _ := declaration.(*ast.FuncDecl)
		if function == nil || function.Body == nil {
			continue
		}
		files := writableFiles(info, function.Body)
		if len(files) == 0 {
			continue
		}
		observeFileUses(info, function, files)
		for _, state := range orderedWritableFiles(files) {
			if !state.written || state.escaped || state.checked {
				continue
			}
			range_, err := ctx.Range(state.discarded)
			if err != nil {
				return nil, err
			}
			findings = append(
				findings,
				Finding{
					MessageKey: "unchecked-file-close",
					Message: fmt.Sprintf(
						"%s discards the error that reports whether data written to the file reached it",
						types.ExprString(state.discarded),
					),
					Range: range_,
					Help: "return or handle the error of a Close or Sync after the last write",
				},
			)
		}
	}
	return findings, nil
}

// writableFiles returns the local variables in body assigned from a call
// that opens an *os.File for writing.
func writableFiles(info *types.Info, body *ast.BlockStmt) map[types.Object]*writableFile {
	files := make(map[types.Object]*writableFile)
	mark := func(name ast.Expr, value ast.Expr, declared bool) {
		identifier, _ := name.(*ast.Ident)
		call, _ := ast.Unparen(value).(*ast.CallExpr)
		if identifier == nil || call == nil || !opensFileForWriting(info, call) {
			return
		}
		if variable, _ := info.ObjectOf(identifier).(*types.Var);
			variable != nil && files[variable] == nil {
			files[variable] = &writableFile{opened: declared}
		}
	}
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			switch node := node.(type) {
			case *ast.AssignStmt:
				if len(node.Rhs) == 1 && len(node.Lhs) == 2 {
					mark(node.Lhs[0], node.Rhs[0], node.Tok == token.DEFINE)
				}
			case *ast.ValueSpec:
				if len(node.Values) == 1 && len(node.Names) == 2 {
					mark(node.Names[0], node.Values[0], true)
				}
			}
			return true
		},
	)
	return files
}

// opensFileForWriting reports whether call is os.Create, os.CreateTemp, or
// os.OpenFile with a constant flag that allows writing.
func opensFileForWriting(info *types.Info, call *ast.CallExpr) bool {
	if len(call.Args) > 0 {
		// A device such as /dev/stderr buffers nothing that Close could
		// fail to write.
		value := info.Types[call.Args[0]].Value
		if value != nil &&
			value.Kind() == constant.String &&
			strings.HasPrefix(constant.StringVal(value), "/dev/") {
			return false
		}
	}
	object := restrictionCallObject(info, call)
	if exactPackageFunction(object, "os", "Create") ||
		exactPackageFunction(object, "os", "CreateTemp") {
		return true
	}
	if !exactPackageFunction(object, "os", "OpenFile") || len(call.Args) != 3 {
		return false
	}
	return openFlagHas(info, object, call.Args[1], "O_WRONLY", "O_RDWR", "O_APPEND", "O_CREATE")
}

// openFlagHas reports whether flag, the flag argument of the os function
// object, is constant and has a bit of any named os constant. The constants
// come from the analyzed os package, whose values differ between platforms.
func openFlagHas(info *types.Info, object types.Object, flag ast.Expr, names ...string) bool {
	value := info.Types[flag].Value
	if value == nil || value.Kind() != constant.Int {
		return false
	}
	bits, _ := constant.Int64Val(value)
	for _, name := range names {
		// Every os package declares the open flags.
		named := object.Pkg().Scope().Lookup(name).(*types.Const)
		bit, _ := constant.Int64Val(constant.ToInt(named.Val()))
		if bits & bit != 0 {
			return true
		}
	}
	return false
}

// observeFileUses records, for each file, whether function writes to it, lets
// it escape, uses the result of its Close or Sync, or discards a Close.
func observeFileUses(
	info *types.Info,
	function *ast.FuncDecl,
	files map[types.Object]*writableFile,
) {
	// holders maps a local that received a writer wrapping a file, such as
	// sink := newSink(file), to that file's state.
	holders := make(map[types.Object]*writableFile)
	inspectIdentifiers(
		function,
		func(identifier *ast.Ident, stack []ast.Node) {
			state := files[info.Uses[identifier]]
			if state == nil {
				return
			}
			observeFileUse(info, identifier, stack, state)
			if holder := wrapperHolder(info, identifier, stack); holder != nil {
				holders[holder] = state
			}
		},
	)
	// A holder that is returned, stored or copied takes the file along.
	inspectIdentifiers(
		function,
		func(identifier *ast.Ident, stack []ast.Node) {
			state := holders[info.Uses[identifier]]
			if state == nil {
				return
			}
			switch parent := stack[len(stack) - 1].(type) {
			case *ast.SelectorExpr, *ast.CallExpr, *ast.BinaryExpr:
			case *ast.AssignStmt:
				for _, target := range parent.Lhs {
					if target == ast.Expr(identifier) {
						return
					}
				}
				state.escaped = true
			default:
				state.escaped = true
			}
		},
	)
}

// inspectIdentifiers calls visit for every identifier in node with the
// nodes that enclose it, innermost last.
func inspectIdentifiers(node ast.Node, visit func(*ast.Ident, []ast.Node)) {
	var stack []ast.Node
	ast.Inspect(
		node,
		func(current ast.Node) bool {
			if current == nil {
				stack = stack[:len(stack) - 1]
				return true
			}
			if identifier, ok := current.(*ast.Ident); ok && len(stack) > 0 {
				visit(identifier, stack)
			}
			stack = append(stack, current)
			return true
		},
	)
}

// wrapperHolder returns the local variable that receives the result of the
// call the file is an argument of, as in sink := newSink(file), or nil
// when there is none or it holds an error or a basic value.
func wrapperHolder(info *types.Info, identifier *ast.Ident, stack []ast.Node) types.Object {
	// The stack starts at the function declaration, so a call argument
	// always has two enclosing nodes.
	call, ok := stack[len(stack) - 1].(*ast.CallExpr)
	if !ok || slices.Index(call.Args, ast.Expr(identifier)) < 0 {
		return nil
	}
	assignment, ok := stack[len(stack) - 2].(*ast.AssignStmt)
	if !ok || len(assignment.Rhs) != 1 || assignment.Rhs[0] != ast.Expr(call) {
		return nil
	}
	holder, ok := assignment.Lhs[0].(*ast.Ident)
	if !ok || holder.Name == "_" {
		return nil
	}
	// An error or a basic value such as a byte count cannot carry the file.
	object := info.ObjectOf(holder)
	if _, basic := object.Type().Underlying().(*types.Basic);
		basic || types.Identical(object.Type(), types.Universe.Lookup("error").Type()) {
		return nil
	}
	return object
}

// observeFileUse classifies one use of a file variable by the nodes that
// enclose it, innermost last.
func observeFileUse(
	info *types.Info,
	identifier *ast.Ident,
	stack []ast.Node,
	state *writableFile,
) {
	parent := stack[len(stack) - 1]
	switch parent := parent.(type) {
	case *ast.SelectorExpr:
		// A file variable is only ever the X of a selector, which always
		// has an enclosing node.
		call, _ := stack[len(stack) - 2].(*ast.CallExpr)
		if call == nil || call.Fun != parent {
			state.escaped = true
			return
		}
		switch parent.Sel.Name {
		case "Write", "WriteString", "WriteAt", "ReadFrom":
			state.written = true
		case "Close", "Sync":
			if !resultDiscarded(stack[:len(stack) - 2]) {
				state.checked = true
			} else if parent.Sel.Name == "Close" &&
				state.discarded == nil &&
				!onFailingBranch(info, stack[:len(stack) - 2]) {
				state.discarded = call
			}
		}
	case *ast.CallExpr:
		// A file is never called, so it is an argument. It is written when
		// the parameter writes, and escapes when the callee may only read
		// it or the call's result outlives the statement.
		if !writerParameter(info, parent, identifier) ||
			resultEscapes(stack[:len(stack) - 1]) {
			state.escaped = true
			return
		}
		state.written = true
	case *ast.AssignStmt:
		// The opening assignment of a declared variable, f, err = os.Create,
		// names the file; any other assignment copies or replaces it.
		if len(parent.Lhs) != 2 ||
			parent.Lhs[0] != ast.Expr(identifier) ||
			len(parent.Rhs) != 1 {
			state.escaped = true
			return
		}
		call, _ := ast.Unparen(parent.Rhs[0]).(*ast.CallExpr)
		if call == nil || !opensFileForWriting(info, call) || state.opened {
			state.escaped = true
			return
		}
		state.opened = true
	case *ast.BinaryExpr:
	// A comparison such as file != nil reads the variable only.
	default:
		state.escaped = true
	}
}

// writerParameter reports whether argument is passed to a parameter of type
// *os.File or of an interface type with a Write([]byte) (int, error) method.
func writerParameter(info *types.Info, call *ast.CallExpr, argument ast.Expr) bool {
	// A conversion such as io.Writer(file), and a builtin such as append,
	// copy the file rather than write it.
	if _, builtin := info.Uses[calledIdentifier(call)].(*types.Builtin); builtin {
		return false
	}
	signature, _ := info.TypeOf(call.Fun).Underlying().(*types.Signature)
	if signature == nil {
		return false
	}
	// A file argument is never spread with ..., so a variadic parameter
	// receives it as one element.
	position := min(slices.Index(call.Args, argument), signature.Params().Len() - 1)
	parameter := signature.Params().At(position).Type()
	if slice, ok := parameter.(*types.Slice);
		ok && signature.Variadic() && position == signature.Params().Len() - 1 {
		parameter = slice.Elem()
	}
	// An *os.File parameter may lock, read, close or keep the file, so it
	// is an escape. A parameter of another type that a file is assignable
	// to is an interface, which writes when its method set has the
	// io.Writer Write.
	if types.Identical(parameter, info.TypeOf(argument)) {
		return false
	}
	method, _, _ := types.LookupFieldOrMethod(parameter, false, nil, "Write")
	write, _ := method.(*types.Func)
	if write == nil {
		return false
	}
	signature = write.Signature()
	return signature.Params().Len() == 1 &&
		signature.Results().Len() == 2 &&
		types.Identical(
			signature.Params().At(0).Type(),
			types.NewSlice(types.Typ[types.Byte]),
		) &&
		types.Identical(signature.Results().At(0).Type(), types.Typ[types.Int])
}

// resultEscapes reports whether the call innermost in stack has a result
// that leaves the statement: it is returned, or assigned to something
// other than a local variable.
func resultEscapes(stack []ast.Node) bool {
	// A call always sits inside a statement of the function.
	index := len(stack) - 1
	for {
		if _, statement := stack[index].(ast.Stmt); statement {
			break
		}
		index--
	}
	switch node := stack[index].(type) {
	case *ast.ReturnStmt:
		return true
	case *ast.AssignStmt:
		for _, target := range node.Lhs {
			if _, local := target.(*ast.Ident); !local {
				return true
			}
		}
	}
	return false
}

// onFailingBranch reports whether the statement innermost in stack sits in
// the body or else block of an if statement, or in a case, and the
// statements after it there end the branch by failing: a return whose last
// result is not nil in a function whose last result is an error, or a
// panic, os.Exit or log Fatal call. The function is already failing, so the
// Close only releases the file.
func onFailingBranch(info *types.Info, stack []ast.Node) bool {
	// A Close statement sits at least in the function's body block.
	statement, _ := stack[len(stack) - 1].(ast.Stmt)
	var list []ast.Stmt
	switch container := stack[len(stack) - 2].(type) {
	case *ast.BlockStmt:
		branch, _ := stack[len(stack) - 3].(*ast.IfStmt)
		if branch == nil || branch.Body != container && branch.Else != ast.Stmt(container) {
			return false
		}
		// The branch an error takes: the body of if err != nil, or the
		// else of if err == nil.
		if branch.Body == container && errorComparison(info, branch.Cond, token.NEQ) ||
			branch.Else == ast.Stmt(container) &&
				errorComparison(info, branch.Cond, token.EQL) {
			return true
		}
		list = container.List
	case *ast.CaseClause:
		list = container.Body
	case *ast.CommClause:
		list = container.Body
	}
	// A statement outside a block or case, such as a switch init, has no
	// statements after it.
	for _, next := range list[slices.Index(list, statement) + 1:] {
		switch next := next.(type) {
		case *ast.ReturnStmt:
			if len(next.Results) == 0 || !returnsError(info, stack) {
				return false
			}
			last, _ := next.Results[len(next.Results) - 1].(*ast.Ident)
			return last == nil || last.Name != "nil"
		case *ast.ExprStmt:
			if call, _ := next.X.(*ast.CallExpr);
				call != nil && endsProcess(info, call) {
				return true
			}
		}
	}
	return false
}

// errorComparison reports whether condition compares an error-typed
// expression with nil by operator.
func errorComparison(info *types.Info, condition ast.Expr, operator token.Token) bool {
	comparison, ok := ast.Unparen(condition).(*ast.BinaryExpr)
	if !ok || comparison.Op != operator {
		return false
	}
	errorType := types.Universe.Lookup("error").Type()
	return info.Types[comparison.Y].IsNil() &&
		types.Identical(info.TypeOf(comparison.X), errorType) ||
		info.Types[comparison.X].IsNil() &&
			types.Identical(info.TypeOf(comparison.Y), errorType)
}

// returnsError reports whether the function innermost in stack has an
// error as its last result.
func returnsError(info *types.Info, stack []ast.Node) bool {
	// The stack starts at the function declaration.
	var signature *types.Signature
	for index := len(stack) - 1; signature == nil; index-- {
		switch function := stack[index].(type) {
		case *ast.FuncLit:
			signature = info.TypeOf(function).(*types.Signature)
		case *ast.FuncDecl:
			signature = info.Defs[function.Name].Type().(*types.Signature)
		}
	}
	results := signature.Results()
	return results.Len() > 0 &&
		types.Identical(
			results.At(results.Len() - 1).Type(),
			types.Universe.Lookup("error").Type(),
		)
}

// endsProcess reports whether call is panic, os.Exit or a log Fatal or
// Panic function.
func endsProcess(info *types.Info, call *ast.CallExpr) bool {
	if builtin, _ := info.Uses[calledIdentifier(call)].(*types.Builtin); builtin != nil {
		return builtin.Name() == "panic"
	}
	object := restrictionCallObject(info, call)
	if exactPackageFunction(object, "os", "Exit") {
		return true
	}
	function, _ := object.(*types.Func)
	return function != nil &&
		function.Pkg() != nil &&
		function.Pkg().Path() == "log" &&
		(strings.HasPrefix(function.Name(), "Fatal") ||
			strings.HasPrefix(function.Name(), "Panic"))
}

// calledIdentifier returns the identifier a call names directly, or nil.
func calledIdentifier(call *ast.CallExpr) *ast.Ident {
	identifier, _ := ast.Unparen(call.Fun).(*ast.Ident)
	return identifier
}

// resultDiscarded reports whether the result of a call, enclosed by stack
// with its innermost node last, is thrown away: the call is a statement, a
// deferred or spawned call, or assigned only to blank identifiers.
func resultDiscarded(stack []ast.Node) bool {
	switch parent := stack[len(stack) - 1].(type) {
	case *ast.ExprStmt, *ast.DeferStmt, *ast.GoStmt:
		return true
	case *ast.AssignStmt:
		for _, target := range parent.Lhs {
			if identifier, _ := target.(*ast.Ident);
				identifier == nil || identifier.Name != "_" {
				return false
			}
		}
		return true
	}
	return false
}

// orderedWritableFiles returns the file states in the order of their first
// discarded Close, so findings follow the source.
func orderedWritableFiles(files map[types.Object]*writableFile) []*writableFile {
	ordered := make([]*writableFile, 0, len(files))
	for _, state := range files {
		if state.discarded != nil {
			ordered = append(ordered, state)
		}
	}
	slices.SortFunc(
		ordered,
		func(left, right *writableFile) int {
			return int(left.discarded.Pos()) - int(right.discarded.Pos())
		},
	)
	return ordered
}
