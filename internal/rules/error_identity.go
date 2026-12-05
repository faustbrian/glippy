package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
)

// errorFunctionScope is one top-level function body of a file together with
// whether it implements an error's own Is or As method, where comparing and
// asserting errors directly is the point.
type errorFunctionScope struct {
	body *ast.BlockStmt
	errorMethod bool
}

// errorFunctionScopes visits every top-level function body of a file: the
// bodies of function declarations and of function literals outside any
// function, such as those in package-level variable initializers. Nested
// function literals belong to the enclosing scope.
func errorFunctionScopes(info *types.Info, file *ast.File, visit func(errorFunctionScope)) {
	for _, declaration := range file.Decls {
		switch declaration := declaration.(type) {
		case *ast.FuncDecl:
			if declaration.Body != nil {
				visit(
					errorFunctionScope{
						body: declaration.Body,
						errorMethod: isErrorIsMethod(info, declaration) ||
							isErrorAsMethod(info, declaration),
					},
				)
			}
		case *ast.GenDecl:
			ast.Inspect(
				declaration,
				func(node ast.Node) bool {
					literal, ok := node.(*ast.FuncLit)
					if !ok {
						return true
					}
					visit(errorFunctionScope{body: literal.Body})
					return false
				},
			)
		}
	}
}

// isErrorIsMethod reports whether a declaration is a method Is(error) bool,
// the hook errors.Is calls.
func isErrorIsMethod(info *types.Info, declaration *ast.FuncDecl) bool {
	signature := declaredMethodSignature(info, declaration, "Is")
	return signature != nil &&
		signature.Params().Len() == 1 &&
		types.Identical(signature.Params().At(0).Type(), errorInterfaceType()) &&
		isBoolResult(signature)
}

// isErrorAsMethod reports whether a declaration is a method As(any) bool,
// the hook errors.As calls.
func isErrorAsMethod(info *types.Info, declaration *ast.FuncDecl) bool {
	signature := declaredMethodSignature(info, declaration, "As")
	if signature == nil || signature.Params().Len() != 1 || !isBoolResult(signature) {
		return false
	}
	parameter, ok := signature.Params().At(0).Type().Underlying().(*types.Interface)
	return ok && parameter.Empty()
}

func declaredMethodSignature(
	info *types.Info,
	declaration *ast.FuncDecl,
	name string,
) *types.Signature {
	if declaration.Recv == nil || declaration.Name.Name != name {
		return nil
	}
	function, _ := info.Defs[declaration.Name].(*types.Func)
	if function == nil {
		return nil
	}
	signature, _ := function.Type().(*types.Signature)
	return signature
}

func isBoolResult(signature *types.Signature) bool {
	if signature.Results().Len() != 1 {
		return false
	}
	basic, ok := signature.Results().At(0).Type().(*types.Basic)
	return ok && basic.Kind() == types.Bool
}

func errorInterfaceType() types.Type {
	return types.Universe.Lookup("error").Type()
}

// hasErrorInterfaceType reports whether an expression's static type is the
// predeclared error interface, so its dynamic value may be a wrapper.
func hasErrorInterfaceType(info *types.Info, expression ast.Expr) bool {
	type_ := info.TypeOf(expression)
	return type_ != nil && types.Identical(type_, errorInterfaceType())
}

// sentinelError returns the package-level variable an expression names when
// that variable's type implements error.
func sentinelError(info *types.Info, expression ast.Expr) *types.Var {
	variable, ok := referencedObject(info, expression).(*types.Var)
	if !ok || variable.Pkg() == nil || variable.Parent() != variable.Pkg().Scope() {
		return nil
	}
	if !isErrorType(variable.Type()) {
		return nil
	}
	return variable
}

// unwrappedErrorSources lists, per sentinel, the functions documented to
// return that sentinel itself rather than a wrapper. It follows
// polyfloyd/go-errorlint v1.8.0, plus pgx v5's Row.Scan, which documents
// ErrNoRows the same way database/sql's Row.Scan does, encoding/xml's Token
// and RawToken and x/net/html's Tokenizer.Err, which document io.EOF at the
// end of input, and bufio.Reader's ReadSlice and Peek, which document
// bufio.ErrBufferFull.
var unwrappedErrorSources = map[string]map[string]bool{
	"io.EOF": {
		"(*archive/tar.Reader).Next": true,
		"(*archive/tar.Reader).Read": true,
		"(*bufio.Reader).Discard": true,
		"(*bufio.Reader).Peek": true,
		"(*bufio.Reader).Read": true,
		"(*bufio.Reader).ReadByte": true,
		"(*bufio.Reader).ReadBytes": true,
		"(*bufio.Reader).ReadLine": true,
		"(*bufio.Reader).ReadSlice": true,
		"(*bufio.Reader).ReadString": true,
		"(*bufio.Scanner).Scan": true,
		"(*bytes.Buffer).Read": true,
		"(*bytes.Buffer).ReadByte": true,
		"(*bytes.Buffer).ReadBytes": true,
		"(*bytes.Buffer).ReadRune": true,
		"(*bytes.Buffer).ReadString": true,
		"(*bytes.Reader).Read": true,
		"(*bytes.Reader).ReadAt": true,
		"(*bytes.Reader).ReadByte": true,
		"(*bytes.Reader).ReadRune": true,
		"(*bytes.Reader).ReadString": true,
		"debug/elf.Open": true,
		"debug/elf.NewFile": true,
		"(io.ReadCloser).Read": true,
		"(io.Reader).Read": true,
		"(io.ReaderAt).ReadAt": true,
		"(*io.LimitedReader).Read": true,
		"(*io.SectionReader).Read": true,
		"(*io.SectionReader).ReadAt": true,
		"io.ReadAtLeast": true,
		"io.ReadFull": true,
		"(*os.File).Read": true,
		"(*os.File).ReadAt": true,
		"(*os.File).ReadDir": true,
		"(*os.File).Readdir": true,
		"(*os.File).Readdirnames": true,
		"(*strings.Reader).Read": true,
		"(*strings.Reader).ReadAt": true,
		"(*strings.Reader).ReadByte": true,
		"(*strings.Reader).ReadRune": true,
		"(*encoding/json.Decoder).Decode": true,
		"(*encoding/json.Decoder).Token": true,
		"(*encoding/csv.Reader).Read": true,
		"(*encoding/xml.Decoder).RawToken": true,
		"(*encoding/xml.Decoder).Token": true,
		"(*golang.org/x/net/html.Tokenizer).Err": true,
		"(*mime/multipart.Reader).NextPart": true,
		"(*mime/multipart.Reader).NextRawPart": true,
	},
	"bufio.ErrBufferFull": {"(*bufio.Reader).Peek": true, "(*bufio.Reader).ReadSlice": true},
	"io.ErrClosedPipe": {"(*io.PipeWriter).Write": true},
	"io.ErrShortBuffer": {"io.ReadAtLeast": true},
	"io.ErrUnexpectedEOF": {"io.ReadAtLeast": true, "io.ReadFull": true},
	"database/sql.ErrNoRows": {"(*database/sql.Row).Scan": true},
	"github.com/jackc/pgx/v5.ErrNoRows": {"(github.com/jackc/pgx/v5.Row).Scan": true},
	"mime.ErrInvalidMediaParameter": {"mime.ParseMediaType": true},
	"mime/multipart.ErrMessageTooLarge": {"(*mime/multipart.Reader).ReadForm": true},
	"net/http.ErrServerClosed": {
		"(*net/http.Server).ListenAndServe": true,
		"(*net/http.Server).ListenAndServeTLS": true,
		"(*net/http.Server).Serve": true,
		"(*net/http.Server).ServeTLS": true,
		"net/http.ListenAndServe": true,
		"net/http.ListenAndServeTLS": true,
		"net/http.Serve": true,
		"net/http.ServeTLS": true,
	},
	"context.Canceled": {"(context.Context).Err": true},
	"context.DeadlineExceeded": {"(context.Context).Err": true},
}

// returnsSentinelUnwrapped reports whether every value an error expression
// can hold in the function body comes from a call documented to return the
// sentinel unwrapped. The expression is either such a call or a local
// variable whose reaching assignment is, through other local variables, such
// a call. When the reaching assignment cannot be determined, every
// assignment to the variable in the body must be such a call.
func returnsSentinelUnwrapped(
	info *types.Info,
	body *ast.BlockStmt,
	expression ast.Expr,
	sentinel *types.Var,
) bool {
	allowed := unwrappedErrorSources[sentinel.Pkg().Path() + "." + sentinel.Name()]
	if allowed == nil {
		return false
	}
	calls, known := assigningCalls(
		info,
		body,
		ast.Unparen(expression),
		make(map[types.Object]bool),
	)
	if !known || len(calls) == 0 {
		return false
	}
	for _, call := range calls {
		names := calledFunctionNames(info, call)
		if !allowed[names[0]] && !allowed[names[1]] {
			return false
		}
	}
	return true
}

// assigningCalls returns the calls whose error result an expression holds.
// known is false when some assignment's source is not a call or a local
// variable that can be followed.
func assigningCalls(
	info *types.Info,
	body *ast.BlockStmt,
	expression ast.Expr,
	visited map[types.Object]bool,
) ([]*ast.CallExpr, bool) {
	switch expression := expression.(type) {
	case *ast.CallExpr:
		return []*ast.CallExpr{expression}, true
	case *ast.Ident:
		variable, ok := info.Uses[expression].(*types.Var)
		if !ok ||
			variable.Parent() == nil ||
			variable.Pkg() == nil ||
			variable.Parent() == variable.Pkg().Scope() {
			return nil, false
		}
		if source, found := reachingSource(info, body, expression, variable); found {
			return assigningCalls(info, body, ast.Unparen(source), visited)
		}
		if visited[variable] {
			return nil, true
		}
		visited[variable] = true
		sources, known := variableSources(info, body, variable)
		calls := make([]*ast.CallExpr, 0, len(sources))
		for _, source := range sources {
			found, ok := assigningCalls(info, body, ast.Unparen(source), visited)
			known = known && ok
			calls = append(calls, found...)
		}
		return calls, known
	default:
		return nil, false
	}
}

// variableSources returns the expressions assigned to a local variable in a
// function body. known is false when the variable is a parameter or result,
// has its address taken, or is assigned in a way that names no single source
// expression.
func variableSources(
	info *types.Info,
	body *ast.BlockStmt,
	variable *types.Var,
) ([]ast.Expr, bool) {
	if !body.Pos().IsValid() ||
		variable.Pos() < body.Pos() ||
		variable.Pos() >= body.End() ||
		isFunctionLiteralSignatureVariable(info, body, variable) {
		return nil, false
	}
	sources := make([]ast.Expr, 0)
	known := true
	sourceFor := func(names []ast.Expr, values []ast.Expr) {
		for index, name := range names {
			identifier, ok := ast.Unparen(name).(*ast.Ident)
			if !ok || info.ObjectOf(identifier) != variable {
				continue
			}
			switch {
			case len(values) == len(names):
				sources = append(sources, values[index])
			case len(values) == 1:
				sources = append(sources, values[0])
			default:
				known = false
			}
		}
	}
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			switch node := node.(type) {
			case *ast.AssignStmt:
				sourceFor(node.Lhs, node.Rhs)
			case *ast.ValueSpec:
				names := make([]ast.Expr, len(node.Names))
				for index, name := range node.Names {
					names[index] = name
				}
				if len(node.Values) > 0 {
					sourceFor(names, node.Values)
				}
			case *ast.UnaryExpr:
				if identifier, ok := ast.Unparen(node.X).(*ast.Ident);
					ok &&
						node.Op == token.AND &&
						info.ObjectOf(identifier) == variable {
					known = false
				}
			case *ast.RangeStmt:
				for _, name := range []ast.Expr{node.Key, node.Value} {
					if identifier, ok := name.(*ast.Ident);
						ok && info.ObjectOf(identifier) == variable {
						known = false
					}
				}
			}
			return true
		},
	)
	return sources, known
}

// calledFunctionNames names a call's function as go-errorlint's allow list
// does: "(receiver).Method" for methods and "path.Function" for functions.
// For a method it gives both the name through the receiver's static type and
// the method's own full name, so (*bytes.Buffer).ReadString matches when the
// receiver is an addressable bytes.Buffer, and (io.Reader).Read matches when
// it is promoted from an embedded io.Reader.
func calledFunctionNames(info *types.Info, call *ast.CallExpr) [2]string {
	selector, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	if !ok {
		return [2]string{}
	}
	if selection, ok := info.Selections[selector]; ok && selection.Kind() == types.MethodVal {
		names := [2]string{fmt.Sprintf("(%s).%s", selection.Recv(), selection.Obj().Name())}
		if method, ok := selection.Obj().(*types.Func); ok {
			names[1] = method.FullName()
		}
		return names
	}
	function, ok := info.Uses[selector.Sel].(*types.Func)
	if !ok || function.Pkg() == nil {
		return [2]string{}
	}
	return [2]string{function.Pkg().Path() + "." + function.Name()}
}

// reachingSource returns the expression assigned to a local variable by the
// one assignment that reaches a use in straight-line code: the nearest
// preceding statement, in the use's block or an enclosing one, that assigns
// the variable directly, with no other assignment to it between that
// statement and the use. It gives up when the use is inside a loop or
// function literal that the assignment is outside of, when the body has a
// goto, when a function literal assigns the variable or its address is
// taken, and when the nearest assigning statement assigns it only in a nested
// statement, such as one branch of an if.
func reachingSource(
	info *types.Info,
	body *ast.BlockStmt,
	use *ast.Ident,
	variable *types.Var,
) (ast.Expr, bool) {
	if !reachingAnalysable(info, body, variable) {
		return nil, false
	}
	path := pathTo(body, use)
	for index := len(path) - 2; index >= 0; index-- {
		child := path[index + 1]
		var preceding []ast.Stmt
		switch parent := path[index].(type) {
		case *ast.ForStmt, *ast.RangeStmt, *ast.FuncLit:
			return nil, false
		case *ast.BlockStmt:
			preceding = statementsBefore(parent.List, child)
		case *ast.CaseClause:
			preceding = statementsBefore(parent.Body, child)
		case *ast.CommClause:
			preceding = statementsBefore(parent.Body, child)
		case *ast.IfStmt:
			preceding = initBefore(parent.Init, child)
		case *ast.SwitchStmt:
			preceding = initBefore(parent.Init, child)
		case *ast.TypeSwitchStmt:
			preceding = initBefore(parent.Init, child)
		}
		for position := len(preceding) - 1; position >= 0; position-- {
			statement := preceding[position]
			if !assignsVariable(info, statement, variable) {
				continue
			}
			source, direct := directAssignment(info, statement, variable)
			if !direct ||
				assignedBetween(info, body, variable, statement.End(), use.Pos()) {
				return nil, false
			}
			return source, true
		}
	}
	return nil, false
}

// reachingAnalysable reports whether straight-line reasoning about a
// variable holds in a body: no goto, no address of the variable, and no
// function literal that assigns it.
func reachingAnalysable(info *types.Info, body *ast.BlockStmt, variable *types.Var) bool {
	analysable := true
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			switch node := node.(type) {
			case *ast.BranchStmt:
				analysable = analysable && node.Tok != token.GOTO
			case *ast.UnaryExpr:
				identifier, ok := ast.Unparen(node.X).(*ast.Ident)
				analysable = analysable &&
					!(ok &&
						node.Op == token.AND &&
						info.ObjectOf(identifier) == variable)
			case *ast.FuncLit:
				// A literal that declares the variable, such as an errgroup
				// task, owns it; only literals that capture it from outside
				// can assign it behind the straight-line order.
				declaresVariable := node.Pos() <= variable.Pos() &&
					variable.Pos() < node.End()
				analysable = analysable &&
					(declaresVariable ||
						!assignsVariable(info, node.Body, variable))
			}
			return analysable
		},
	)
	return analysable
}

// pathTo returns the nodes from root down to target, both included.
func pathTo(root ast.Node, target ast.Node) []ast.Node {
	var path []ast.Node
	var stack []ast.Node
	ast.Inspect(
		root,
		func(node ast.Node) bool {
			if path != nil {
				return false
			}
			if node == nil {
				stack = stack[:len(stack) - 1]
				return true
			}
			if node == target {
				path = append(append([]ast.Node(nil), stack...), node)
				return false
			}
			if node.Pos() > target.Pos() || target.End() > node.End() {
				return false
			}
			// Inspect calls the function with nil after the children of a
			// node it entered, which pops the node again.
			stack = append(stack, node)
			return true
		},
	)
	return path
}

func statementsBefore(list []ast.Stmt, child ast.Node) []ast.Stmt {
	for index, statement := range list {
		if statement == child {
			return list[:index]
		}
	}
	return nil
}

func initBefore(init ast.Stmt, child ast.Node) []ast.Stmt {
	if init == nil || init == child {
		return nil
	}
	return []ast.Stmt{init}
}

// assignsVariable reports whether a node assigns or declares the variable
// anywhere inside it.
func assignsVariable(info *types.Info, node ast.Node, variable *types.Var) bool {
	found := false
	assigned := func(expression ast.Expr) {
		identifier, ok := ast.Unparen(expression).(*ast.Ident)
		found = found || ok && info.ObjectOf(identifier) == variable
	}
	ast.Inspect(
		node,
		func(node ast.Node) bool {
			switch node := node.(type) {
			case *ast.AssignStmt:
				for _, name := range node.Lhs {
					assigned(name)
				}
			case *ast.ValueSpec:
				for _, name := range node.Names {
					assigned(name)
				}
			case *ast.RangeStmt:
				if node.Key != nil {
					assigned(node.Key)
				}
				if node.Value != nil {
					assigned(node.Value)
				}
			}
			return !found
		},
	)
	return found
}

// directAssignment returns the expression a statement assigns to the
// variable when the statement itself is that assignment.
func directAssignment(info *types.Info, statement ast.Stmt, variable *types.Var) (ast.Expr, bool) {
	var names, values []ast.Expr
	switch statement := statement.(type) {
	case *ast.AssignStmt:
		if statement.Tok != token.ASSIGN && statement.Tok != token.DEFINE {
			return nil, false
		}
		names, values = statement.Lhs, statement.Rhs
	case *ast.DeclStmt:
		declaration, ok := statement.Decl.(*ast.GenDecl)
		if !ok || len(declaration.Specs) != 1 {
			return nil, false
		}
		spec, ok := declaration.Specs[0].(*ast.ValueSpec)
		if !ok {
			return nil, false
		}
		for _, name := range spec.Names {
			names = append(names, name)
		}
		values = spec.Values
	default:
		return nil, false
	}
	for index, name := range names {
		identifier, ok := ast.Unparen(name).(*ast.Ident)
		if !ok || info.ObjectOf(identifier) != variable {
			continue
		}
		switch {
		case len(values) == len(names):
			return values[index], true
		case len(values) == 1:
			return values[0], true
		}
	}
	return nil, false
}

// assignedBetween reports whether the variable is assigned anywhere in the
// body between two positions.
func assignedBetween(
	info *types.Info,
	body *ast.BlockStmt,
	variable *types.Var,
	start token.Pos,
	end token.Pos,
) bool {
	found := false
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			if found || node == nil || node.End() <= start || node.Pos() >= end {
				return false
			}
			if statement, ok := node.(ast.Stmt);
				ok &&
					statement.Pos() >= start &&
					statement.End() <= end &&
					assignsVariable(info, statement, variable) {
				found = true
			}
			return !found
		},
	)
	return found
}

// holdsOnlySentinels reports whether a local variable can hold only
// package-level error variables: every assignment to it in the body assigns
// one, or it is the value of a range over a composite literal of them, as in
// for _, known := range []error{ErrA, ErrB}.
func holdsOnlySentinels(info *types.Info, body *ast.BlockStmt, expression ast.Expr) bool {
	identifier, ok := ast.Unparen(expression).(*ast.Ident)
	if !ok {
		return false
	}
	variable, ok := info.Uses[identifier].(*types.Var)
	if !ok || variable.Pkg() == nil || variable.Parent() == variable.Pkg().Scope() {
		return false
	}
	ranged := false
	sentinelsOnly := true
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			statement, ok := node.(*ast.RangeStmt)
			if !ok || statement.Value == nil {
				return sentinelsOnly
			}
			value, ok := statement.Value.(*ast.Ident)
			if !ok || info.ObjectOf(value) != variable {
				return true
			}
			ranged = true
			literal, ok := ast.Unparen(statement.X).(*ast.CompositeLit)
			if !ok || len(literal.Elts) == 0 {
				sentinelsOnly = false
				return false
			}
			for _, element := range literal.Elts {
				sentinelsOnly = sentinelsOnly && sentinelError(info, element) != nil
			}
			return sentinelsOnly
		},
	)
	if ranged {
		return sentinelsOnly && !assignedOutsideRange(info, body, variable)
	}
	sources, known := variableSources(info, body, variable)
	if !known || len(sources) == 0 {
		return false
	}
	for _, source := range sources {
		if sentinelError(info, source) == nil {
			return false
		}
	}
	return true
}

// assignedOutsideRange reports whether anything other than the range
// statement defining the variable assigns it or takes its address.
func assignedOutsideRange(info *types.Info, body *ast.BlockStmt, variable *types.Var) bool {
	assigned := false
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			switch node := node.(type) {
			case *ast.AssignStmt:
				assigned = assigned || assignsVariable(info, node, variable)
			case *ast.UnaryExpr:
				identifier, ok := ast.Unparen(node.X).(*ast.Ident)
				assigned = assigned ||
					ok &&
						node.Op == token.AND &&
						info.ObjectOf(identifier) == variable
			}
			return !assigned
		},
	)
	return assigned
}

// isFunctionLiteralSignatureVariable reports whether a variable is a
// parameter or result of a function literal in the body, whose value comes
// from the literal's caller rather than from assignments in the body.
func isFunctionLiteralSignatureVariable(
	info *types.Info,
	body *ast.BlockStmt,
	variable *types.Var,
) bool {
	found := false
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			literal, ok := node.(*ast.FuncLit)
			if !ok || found {
				return !found
			}
			for _, list := range
				[]*ast.FieldList{literal.Type.Params, literal.Type.Results} {
				if list == nil {
					continue
				}
				for _, field := range list.List {
					for _, name := range field.Names {
						found = found || info.Defs[name] == variable
					}
				}
			}
			return !found
		},
	)
	return found
}
