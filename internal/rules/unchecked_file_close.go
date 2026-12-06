package rules

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/types"
	"os"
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
		Documentation: "A write to an *os.File can be reported as failed only by Close, for example when a network file system or a full disk refuses data the kernel accepted earlier. defer f.Close(), f.Close() as a statement or _ = f.Close() on a file opened for writing throws that error away, so the function reports success for data that was lost. unchecked-writer-error covers buffered and encoding writers but not *os.File. The rule reports the first such discarded Close of a local *os.File assigned from os.Create, os.CreateTemp or os.OpenFile with a constant flag that opens it for writing, when the function also writes to the file, by a Write, WriteString, WriteAt or ReadFrom call or by passing it to another call, and never uses the result of a Close or Sync call on it.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFile},
		Categories: []Category{CategoryCorrectness, CategorySuspicious},
		KnownLimitations: []string{
			"Only a local variable assigned directly from os.Create, os.CreateTemp or os.OpenFile is followed, within one top-level function including its function literals; a file returned, stored, assigned to another variable, reassigned or whose address is taken is not reported, because another owner may close it or the variable names more than one file.",
			"os.OpenFile counts only with a constant flag that includes os.O_WRONLY, os.O_RDWR, os.O_APPEND or os.O_CREATE.",
			"A checked Close or Sync anywhere in the function accepts every discarded Close of that file, such as a deferred Close kept as a safety net beside an explicit checked Close, without checking that the checked call runs on every successful return path.",
			"Passing the file to any call counts as writing to it.",
			"A discarded Close in the body of an if statement or a case, directly followed by a return whose last result is not nil, is on a failing path and is not reported, nor is a file opened at a constant path under /dev/, such as /dev/stderr, which buffers nothing for Close to lose.",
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
		observeFileUses(info, function.Body, files)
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
	mark := func(name ast.Expr, value ast.Expr) {
		identifier, _ := name.(*ast.Ident)
		call, _ := ast.Unparen(value).(*ast.CallExpr)
		if identifier == nil || call == nil || !opensFileForWriting(info, call) {
			return
		}
		if variable, _ := info.ObjectOf(identifier).(*types.Var); variable != nil {
			files[variable] = &writableFile{}
		}
	}
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			switch node := node.(type) {
			case *ast.AssignStmt:
				if len(node.Rhs) == 1 && len(node.Lhs) == 2 {
					mark(node.Lhs[0], node.Rhs[0])
				}
			case *ast.ValueSpec:
				if len(node.Values) == 1 && len(node.Names) == 2 {
					mark(node.Names[0], node.Values[0])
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
	value := info.Types[call.Args[1]].Value
	if value == nil || value.Kind() != constant.Int {
		return false
	}
	flag, exact := constant.Int64Val(value)
	writing := int64(os.O_WRONLY | os.O_RDWR | os.O_APPEND | os.O_CREATE)
	return exact && flag & writing != 0
}

// observeFileUses records, for each file, whether body writes to it, lets
// it escape, uses the result of its Close or Sync, or discards a Close.
func observeFileUses(info *types.Info, body *ast.BlockStmt, files map[types.Object]*writableFile) {
	var stack []ast.Node
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			if node == nil {
				stack = stack[:len(stack) - 1]
				return true
			}
			defer func() {
				stack = append(stack, node)
			}()
			identifier, _ := node.(*ast.Ident)
			if identifier == nil {
				return true
			}
			state := files[info.Uses[identifier]]
			if state == nil || len(stack) == 0 {
				return true
			}
			observeFileUse(identifier, stack, state)
			return true
		},
	)
}

// observeFileUse classifies one use of a file variable by the nodes that
// enclose it, innermost last.
func observeFileUse(identifier *ast.Ident, stack []ast.Node, state *writableFile) {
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
				!followedByErrorReturn(stack[:len(stack) - 2]) {
				state.discarded = call
			}
		}
	case *ast.CallExpr:
		// A file is never called, so it is an argument.
		state.written = true
	case *ast.BinaryExpr:
	// A comparison such as file != nil reads the variable only.
	default:
		state.escaped = true
	}
}

// followedByErrorReturn reports whether the statement innermost in stack
// sits in the body of an if statement or a case, the branch a failure
// takes, and is directly followed there by a return whose last result is
// not nil: the function is already failing, so the Close only releases the
// file.
func followedByErrorReturn(stack []ast.Node) bool {
	if len(stack) < 3 {
		return false
	}
	statement, _ := stack[len(stack) - 1].(ast.Stmt)
	var list []ast.Stmt
	switch container := stack[len(stack) - 2].(type) {
	case *ast.BlockStmt:
		if branch, _ := stack[len(stack) - 3].(*ast.IfStmt);
			branch == nil || branch.Body != container {
			return false
		}
		list = container.List
	case *ast.CaseClause:
		list = container.Body
	case *ast.CommClause:
		list = container.Body
	}
	for index, candidate := range list {
		if candidate != statement || index + 1 == len(list) {
			continue
		}
		next, _ := list[index + 1].(*ast.ReturnStmt)
		if next == nil || len(next.Results) == 0 {
			return false
		}
		last, _ := next.Results[len(next.Results) - 1].(*ast.Ident)
		return last == nil || last.Name != "nil"
	}
	return false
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
