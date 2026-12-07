package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
)

type httpErrorWithoutReturnRule struct{}

// NewHTTPErrorWithoutReturnRule constructs the rule for handlers that keep
// using the response writer after http.Error.
func NewHTTPErrorWithoutReturnRule() Rule {
	return httpErrorWithoutReturnRule{}
}

func (httpErrorWithoutReturnRule) Metadata() Metadata {
	return Metadata{
		ID: "http-error-without-return",
		Summary: "detects handlers that keep using the response writer after http.Error",
		Documentation: "http.Error writes the status line and an error body, but it does not stop the handler. Code after it that writes to the same ResponseWriter appends a second body to the error response, and a later WriteHeader call only logs \"superfluous response.WriteHeader\". The client receives a 500 with the success payload glued on, or a success body it should never have seen. Return right after http.Error.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFuncDecl, NodeFuncLit},
		Categories: []Category{CategoryCorrectness, CategorySuspicious},
		KnownLimitations: []string{
			"Only http.Error statements whose writer argument is a plain variable are checked, and a later use means any mention of that variable, including in a function literal, except reads of its struct fields whose type does not implement io.Writer.",
			"The statements that run next are followed through the rest of the block, into the next case on fallthrough, out of the enclosing or labeled statement on break, and out of enclosing if, switch, select, and plain blocks; a loop body that ends lets the loop continue, so the rule stops there, and it stops at return, continue, goto, panic, os.Exit, and log.Fatal calls.",
			"A compound statement that mentions the writer in any branch counts as a use, even when that branch cannot run after the error.",
			"No fix is offered because whether to return or restructure the handler is a program decision.",
		},
		Examples: []Example{
			{
				Title: "Return after writing the error",
				Incorrect: "if err != nil {\n\thttp.Error(w, err.Error(), http.StatusBadRequest)\n}\njson.NewEncoder(w).Encode(result)",
				Correct: "if err != nil {\n\thttp.Error(w, err.Error(), http.StatusBadRequest)\n\treturn\n}\njson.NewEncoder(w).Encode(result)",
			},
		},
	}
}

// statementSite is one statement list and the position of a statement in it.
type statementSite struct {
	list []ast.Stmt
	index int
	// owner is the node that holds the list: a block, case clause, or
	// communication clause.
	owner ast.Node
}

func (httpErrorWithoutReturnRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	if ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf("http-error-without-return requires type information")
	}
	var body *ast.BlockStmt
	switch function := node.(type) {
	case *ast.FuncDecl:
		body = function.Body
	case *ast.FuncLit:
		body = function.Body
	default:
		return nil, fmt.Errorf(
			"http-error-without-return requires a function declaration or literal",
		)
	}
	if body == nil {
		return nil, nil
	}
	info := ctx.Info()
	findings := make([]Finding, 0)
	// path holds the enclosing statement sites from the function body inward.
	var path []statementSite
	var walk func(list []ast.Stmt, owner ast.Node) error
	walk = func(list []ast.Stmt, owner ast.Node) error {
		for index, statement := range list {
			path = append(path, statementSite{list: list, index: index, owner: owner})
			if writer := httpErrorWriter(info, statement); writer != nil {
				if use := firstWriterUseAfter(info, path, writer); use != nil {
					errorRange, err := ctx.Range(unlabeled(statement))
					if err != nil {
						return err
					}
					useRange, err := ctx.Range(use)
					if err != nil {
						return err
					}
					findings = append(
						findings,
						Finding{
							MessageKey: "http-error-without-return",
							Message: fmt.Sprintf(
								"the handler keeps using %s after http.Error has written the error response",
								writer.Name(),
							),
							Range: errorRange,
							Label: "error response written here",
							Related: []Related{
								{
									Range: useRange,
									Message: "writer used again here",
									Label: "writer used again here",
								},
							},
							Help: "return right after http.Error",
						},
					)
				}
			}
			for _, child := range childStatementLists(statement) {
				if err := walk(child.list, child.owner); err != nil {
					return err
				}
			}
			path = path[:len(path) - 1]
		}
		return nil
	}
	if err := walk(body.List, body); err != nil {
		return nil, err
	}
	return findings, nil
}

type statementList struct {
	list []ast.Stmt
	owner ast.Node
}

// childStatementLists returns the statement lists nested directly in the
// statement, without entering function literals.
func childStatementLists(statement ast.Stmt) []statementList {
	switch value := statement.(type) {
	case *ast.BlockStmt:
		return []statementList{{value.List, value}}
	case *ast.LabeledStmt:
		return childStatementLists(value.Stmt)
	case *ast.IfStmt:
		lists := []statementList{{value.Body.List, value.Body}}
		if value.Else != nil {
			lists = append(lists, childStatementLists(value.Else)...)
		}
		return lists
	case *ast.ForStmt:
		return []statementList{{value.Body.List, value.Body}}
	case *ast.RangeStmt:
		return []statementList{{value.Body.List, value.Body}}
	case *ast.SwitchStmt:
		return clauseLists(value.Body)
	case *ast.TypeSwitchStmt:
		return clauseLists(value.Body)
	case *ast.SelectStmt:
		return clauseLists(value.Body)
	default:
		return nil
	}
}

func clauseLists(body *ast.BlockStmt) []statementList {
	var lists []statementList
	for _, clause := range body.List {
		switch value := clause.(type) {
		case *ast.CaseClause:
			lists = append(lists, statementList{value.Body, value})
		case *ast.CommClause:
			lists = append(lists, statementList{value.Body, value})
		}
	}
	return lists
}

// httpErrorWriter returns the writer variable of an http.Error statement.
func httpErrorWriter(info *types.Info, statement ast.Stmt) types.Object {
	expression, _ := unlabeled(statement).(*ast.ExprStmt)
	if expression == nil {
		return nil
	}
	call, _ := ast.Unparen(expression.X).(*ast.CallExpr)
	if call == nil || len(call.Args) != 3 {
		return nil
	}
	function := directStandardFunction(info, call.Fun, "net/http")
	if function == nil || function.Name() != "Error" {
		return nil
	}
	identifier, _ := ast.Unparen(call.Args[0]).(*ast.Ident)
	if identifier == nil {
		return nil
	}
	variable, _ := info.Uses[identifier].(*types.Var)
	if variable == nil {
		return nil
	}
	return variable
}

// firstWriterUseAfter follows the statements that run after the innermost
// site of the path and returns the first mention of the writer, or nil when
// control leaves first. It follows fallthrough into the next case and break
// out of the enclosing or labeled statement, and continues after an enclosing
// if, switch, select, or block when its list ends.
func firstWriterUseAfter(info *types.Info, path []statementSite, writer types.Object) ast.Node {
	level := len(path) - 1
	list := path[level].list
	index := path[level].index + 1
	// clause is the case clause whose body is being scanned. It moves on with
	// each fallthrough, so chained fallthroughs make progress.
	clause := path[level].owner
	for {
		for index < len(list) {
			statement := unlabeled(list[index])
			if use := writerMention(info, statement, writer); use != nil {
				return use
			}
			if branch, ok := statement.(*ast.BranchStmt); ok {
				switch branch.Tok {
				case token.FALLTHROUGH:
					next := nextCaseClause(path, level, clause)
					if next == nil {
						return nil
					}
					list, index, clause = next.Body, 0, next
					continue
				case token.BREAK:
					target := breakTarget(path, level, branch.Label)
					if target < 0 {
						return nil
					}
					level = target
					list, index, clause = path[level].list, path[level].index +
						1, path[level].owner
					continue
				default:
					return nil
				}
			}
			if leavesFlow(info, statement) {
				return nil
			}
			index++
		}
		// The list ended. Continue after the statement that holds it, unless
		// that statement is a loop, whose next iteration is unknown here.
		if level == 0 {
			return nil
		}
		if !fallsOutOf(path[level - 1].list[path[level - 1].index]) {
			return nil
		}
		level--
		list, index, clause = path[level].list, path[level].index + 1, path[level].owner
	}
}

func unlabeled(statement ast.Stmt) ast.Stmt {
	for {
		labeled, ok := statement.(*ast.LabeledStmt)
		if !ok {
			return statement
		}
		statement = labeled.Stmt
	}
}

// nextCaseClause returns the case clause after current, the clause whose
// list is being scanned at the level, or nil when there is none. An empty
// clause is still returned, so its end leaves the switch.
func nextCaseClause(path []statementSite, level int, current ast.Node) *ast.CaseClause {
	clause, _ := current.(*ast.CaseClause)
	if clause == nil || level == 0 {
		return nil
	}
	switch_, _ := unlabeled(path[level - 1].list[path[level - 1].index]).(*ast.SwitchStmt)
	if switch_ == nil {
		return nil
	}
	for index, candidate := range switch_.Body.List {
		if candidate == clause && index + 1 < len(switch_.Body.List) {
			next, _ := switch_.Body.List[index + 1].(*ast.CaseClause)
			return next
		}
	}
	return nil
}

// breakTarget returns the path level of the statement a break leaves: the
// innermost enclosing loop, switch, or select, or the statement with the
// break's label. It returns -1 when there is none.
func breakTarget(path []statementSite, level int, label *ast.Ident) int {
	for target := level - 1; target >= 0; target-- {
		statement := path[target].list[path[target].index]
		if label != nil {
			labeled, ok := statement.(*ast.LabeledStmt)
			if ok && labeled.Label.Name == label.Name {
				return target
			}
			continue
		}
		switch unlabeled(statement).(type) {
		case *ast.ForStmt,
			*ast.RangeStmt,
			*ast.SwitchStmt,
			*ast.TypeSwitchStmt,
			*ast.SelectStmt:
			return target
		}
	}
	return -1
}

// fallsOutOf reports whether finishing one of the statement's nested lists
// continues with the statement after it.
func fallsOutOf(statement ast.Stmt) bool {
	switch unlabeled(statement).(type) {
	case *ast.IfStmt, *ast.BlockStmt, *ast.SwitchStmt, *ast.TypeSwitchStmt, *ast.SelectStmt:
		return true
	default:
		return false
	}
}

// writerMention returns the first identifier in the statement that refers to
// the writer, including inside function literals, which may run later. Reads
// of the writer's struct fields, such as a recorded status, do not count
// unless the field is itself an io.Writer, such as an embedded
// http.ResponseWriter.
func writerMention(info *types.Info, statement ast.Stmt, writer types.Object) ast.Node {
	var use ast.Node
	ast.Inspect(
		statement,
		func(node ast.Node) bool {
			if use != nil {
				return false
			}
			switch value := node.(type) {
			case *ast.SelectorExpr:
				identifier, ok := ast.Unparen(value.X).(*ast.Ident)
				selection := info.Selections[value]
				if ok &&
					info.Uses[identifier] == writer &&
					selection != nil &&
					selection.Kind() == types.FieldVal &&
					!types.Implements(
						selection.Obj().Type(),
						ioWriterInterface,
					) {
					return false
				}
			case *ast.Ident:
				if info.Uses[value] == writer {
					use = value
					return false
				}
			}
			return true
		},
	)
	return use
}

// ioWriterInterface is the method set of io.Writer.
var ioWriterInterface = types.
	NewInterfaceType(
		[]*types.Func{
			types.NewFunc(
				token.NoPos,
				nil,
				"Write",
				types.NewSignatureType(
					nil,
					nil,
					nil,
					types.NewTuple(
						types.NewParam(
							token.NoPos,
							nil,
							"p",
							types.NewSlice(types.Typ[types.Byte]),
						),
					),
					types.NewTuple(
						types.NewParam(
							token.NoPos,
							nil,
							"n",
							types.Typ[types.Int],
						),
						types.NewParam(
							token.NoPos,
							nil,
							"err",
							types.Universe.Lookup("error").Type(),
						),
					),
					false,
				),
			),
		},
		nil,
	).
	Complete()

// leavesFlow reports whether the statement always leaves the straight-line
// flow: a return, a branch, or a call that does not return.
func leavesFlow(info *types.Info, statement ast.Stmt) bool {
	switch value := unlabeled(statement).(type) {
	case *ast.ReturnStmt:
		return true
	case *ast.BranchStmt:
		return value.Tok != token.FALLTHROUGH
	case *ast.ExprStmt:
		call, _ := ast.Unparen(value.X).(*ast.CallExpr)
		if call == nil {
			return false
		}
		if identifier, ok := ast.Unparen(call.Fun).(*ast.Ident); ok {
			if builtin, ok := info.Uses[identifier].(*types.Builtin);
				ok && builtin.Name() == "panic" {
				return true
			}
		}
		if function := directStandardFunction(info, call.Fun, "os");
			function != nil && function.Name() == "Exit" {
			return true
		}
		function := directStandardFunction(info, call.Fun, "log")
		return function != nil &&
			(function.Name() == "Fatal" ||
				function.Name() == "Fatalf" ||
				function.Name() == "Fatalln")
	default:
		return false
	}
}
