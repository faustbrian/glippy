// Package transactionrollback enforces immediate rollback ownership for
// configured transaction constructors.
//
// Use New to recognize configured assignment, optional terminating error guard,
// then immediate deferred rollback or ownership return. Only those local syntax
// shapes establish the policy; this does not prove rollback execution, success,
// transaction isolation or cleanup through arbitrary wrappers. The analyzer owns
// no transaction and runs no target code. Returned descriptors and exported Rule
// metadata must not be mutated concurrently with execution.
//
// Glippy diverges from go-analysis v1.4.0 here: a deferred function literal
// that takes no arguments establishes ownership when a top-level statement of
// its body evaluates the rollback call on the transaction unconditionally
// before any return, goto, panic, or runtime.Goexit. Only these statement
// forms count: an expression statement, an assignment, and an if statement's
// init or condition. Within them the call counts as a call argument, the
// operand of a unary operator, either operand of a binary operator other than
// && and ||, or the left operand of && and ||; a constant expression never
// counts. A rollback in any other form, such as under if, switch, select or a
// loop, in a switch or select init, a var declaration, a labelled statement,
// a nested function literal, or the right operand of && or ||, is reported.
// Because the literal reads the variable when it runs, the closure counts only
// when the constructor's := declares the variable and nothing in the function
// assigns it again, ranges into it, increments it, or takes its address.
package transactionrollback

import (
	"errors"
	"go/ast"
	"go/token"
	"go/types"
	"path"
	"strings"

	shared "github.com/faustbrian/glippy/internal/policy/upstream/analysis"
	"golang.org/x/tools/go/analysis"
)

const ruleID = "lifecycle/transaction-rollback"

// Transaction identifies one transaction constructor and its rollback
// contract.
type Transaction struct {
	// Package is the configured import path, not a filesystem path.
	Package string
	// Symbol names a Function or Type.Method; matching uses the resolved Go object.
	Symbol string
	// Result selects the zero-based result position; zero selects the first result.
	Result int
	// RollbackMethod names the instance method that must establish rollback
	// ownership.
	RollbackMethod string
}

// Options configures transaction rollback ownership contracts.
type Options struct {
	// Transactions lists exact rollback contracts; nil makes this check inactive.
	Transactions []Transaction
}

type symbolKey struct {
	packagePath string
	symbol string
}

// Rule is the stable metadata for transaction rollback ownership.
var Rule = shared.Rule{
	ID: ruleID,
	Category: shared.CategoryLifecycle,
	Severity: shared.SeverityError,
	DefaultStatus: shared.StatusAdvisory,
	Rationale: "A transaction without immediate rollback ownership can remain open on early returns and failed commits.",
	Remediation: "After the constructor error guard, immediately defer Rollback on the transaction before performing work.",
	IntroducedVersion: "0.1.0",
	Configuration: shared.ConfigurationSchema{
		Properties: map[string]shared.ConfigurationProperty{
			"transactions": {
				Type: shared.ConfigurationArray,
				Description: "Exact constructors, transaction result positions, and rollback methods.",
			},
		},
	},
}

// Analyzer is inactive until transaction contracts are configured.
var Analyzer, _ = New(Options{})

// New validates transaction contracts and constructs an analyzer.
func New(options Options) (*analysis.Analyzer, error) {
	transactions := make(map[symbolKey]Transaction, len(options.Transactions))
	for _, transaction := range options.Transactions {
		if !exactPackage(transaction.Package) || !validSymbol(transaction.Symbol) {
			return nil, errors.New(
				"transaction constructors require an exact package and Function or Type.Method symbol",
			)
		}
		if transaction.Result < 0 {
			return nil, errors.New("transaction result position must be non-negative")
		}
		if !token.IsIdentifier(transaction.RollbackMethod) ||
			transaction.RollbackMethod == "_" {
			return nil, errors.New("transaction rollback method must be an identifier")
		}
		key := symbolKey{transaction.Package, transaction.Symbol}
		if _, duplicate := transactions[key]; duplicate {
			return nil, errors.New(
				"transaction policy contains a duplicate constructor",
			)
		}
		transactions[key] = transaction
	}

	return &analysis.Analyzer{
		Name: "transactionrollback",
		Doc: Rule.Rationale,
		Run: func(pass *analysis.Pass) (any, error) {
			if len(transactions) == 0 {
				return nil, nil
			}
			for _, file := range pass.Files {
				ast.Inspect(
					file,
					func(node ast.Node) bool {
						if block, ok := node.(*ast.BlockStmt); ok {
							analyzeBlock(
								pass,
								file,
								block,
								transactions,
							)
						}
						return true
					},
				)
			}
			return nil, nil
		},
	}, nil
}

func analyzeBlock(
	pass *analysis.Pass,
	file *ast.File,
	block *ast.BlockStmt,
	transactions map[symbolKey]Transaction,
) {
	for index, statement := range block.List {
		analyzeStatement(pass, file, block, index, statement, transactions)
	}
}

func analyzeStatement(
	pass *analysis.Pass,
	file *ast.File,
	block *ast.BlockStmt,
	index int,
	statement ast.Stmt,
	transactions map[symbolKey]Transaction,
) {
	assignment, ok := statement.(*ast.AssignStmt)
	if !ok || len(assignment.Rhs) != 1 {
		return
	}
	call, ok := assignment.Rhs[0].(*ast.CallExpr)
	if !ok {
		return
	}
	function, ok := calledObject(pass, call.Fun).(*types.Func)
	if !ok {
		return
	}
	if function.Pkg() == nil {
		return
	}
	key := symbolKey{function.Pkg().Path(), functionSymbol(function)}
	transaction, configured := transactions[key]
	if !configured {
		return
	}
	if transaction.Result >= len(assignment.Lhs) {
		return
	}
	identifier, ok := assignment.Lhs[transaction.Result].(*ast.Ident)
	if !ok {
		return
	}
	if identifier.Name == "_" {
		report(pass, call, key, transaction)
		return
	}
	transactionObject := assignedObject(pass, identifier)
	// A deferred literal reads the variable when it runs, not when the defer
	// statement runs, so it owns the rollback only while the variable still
	// holds this transaction: declared here and never bound again.
	closureOwner := func() bool {
		return pass.TypesInfo.Defs[identifier] != nil &&
			!rebound(pass, file, transactionObject)
	}
	next := index + 1
	if next < len(block.List) {
		if isRollbackDefer(
			pass,
			block.List[next],
			transactionObject,
			transaction,
			closureOwner,
		) {
			return
		}
	}
	errorObject := assignedError(pass, assignment, transaction.Result)
	if errorObject != nil && next < len(block.List) {
		if isTerminatingErrorGuard(pass, block.List[next], errorObject) {
			next++
		}
	}
	if next < len(block.List) {
		if isRollbackDefer(
			pass,
			block.List[next],
			transactionObject,
			transaction,
			closureOwner,
		) {
			return
		}
		if isOwnershipReturn(pass, block.List[next], transactionObject) {
			return
		}
	}
	report(pass, call, key, transaction)
}

func report(pass *analysis.Pass, call *ast.CallExpr, key symbolKey, transaction Transaction) {
	pass.Reportf(
		call.Pos(),
		"%s: transaction from %s.%s must immediately establish deferred %s ownership",
		ruleID,
		key.packagePath,
		key.symbol,
		transaction.RollbackMethod,
	)
}

func assignedObject(pass *analysis.Pass, identifier *ast.Ident) types.Object {
	if object := pass.TypesInfo.Defs[identifier]; object != nil {
		return object
	}
	return pass.TypesInfo.Uses[identifier]
}

func assignedError(
	pass *analysis.Pass,
	assignment *ast.AssignStmt,
	transactionResult int,
) types.Object {
	errorType := types.Universe.Lookup("error").Type()
	for index, expression := range assignment.Lhs {
		if index != transactionResult {
			identifier, ok := expression.(*ast.Ident)
			if ok {
				if identifier.Name != "_" {
					object := assignedObject(pass, identifier)
					if object != nil {
						if types.AssignableTo(object.Type(), errorType) {
							return object
						}
					}
				}
			}
		}
	}
	return nil
}

func isRollbackDefer(
	pass *analysis.Pass,
	statement ast.Stmt,
	transactionObject types.Object,
	transaction Transaction,
	closureOwner func() bool,
) bool {
	deferred, ok := statement.(*ast.DeferStmt)
	if !ok {
		return false
	}
	if isRollbackCall(pass, deferred.Call, transactionObject, transaction) {
		return true
	}
	literal, ok := unparen(deferred.Call.Fun).(*ast.FuncLit)
	if !ok || len(deferred.Call.Args) != 0 {
		return false
	}
	return closureRollsBack(pass, literal.Body, transactionObject, transaction) &&
		closureOwner()
}

// rebound reports whether object is assigned, incremented, ranged into or
// has its address taken anywhere in file after its declaration. A local's
// scope lies inside one function, so the file holds every such use.
func rebound(pass *analysis.Pass, file *ast.File, object types.Object) bool {
	refers := func(expression ast.Expr) bool {
		identifier, ok := unparen(expression).(*ast.Ident)
		return ok &&
			identifier.Pos() != object.Pos() &&
			pass.TypesInfo.ObjectOf(identifier) == object
	}
	found := false
	ast.Inspect(
		file,
		func(node ast.Node) bool {
			switch node := node.(type) {
			case *ast.AssignStmt:
				for _, target := range node.Lhs {
					found = found || refers(target)
				}
			case *ast.IncDecStmt:
				found = found || refers(node.X)
			case *ast.RangeStmt:
				found = found || refers(node.Key) || refers(node.Value)
			case *ast.UnaryExpr:
				found = found || (node.Op == token.AND && refers(node.X))
			}
			return !found
		},
	)
	return found
}

// closureRollsBack reports whether a deferred function literal calls the
// rollback method on every path: a top-level statement must evaluate the call
// unconditionally before any statement that can leave the literal.
func closureRollsBack(
	pass *analysis.Pass,
	body *ast.BlockStmt,
	transactionObject types.Object,
	transaction Transaction,
) bool {
	for _, statement := range body.List {
		if statementRollsBack(pass, statement, transactionObject, transaction) {
			return true
		}
		if canLeave(pass, statement) {
			return false
		}
	}
	return false
}

// statementRollsBack reports whether executing statement always evaluates the
// rollback call, counting only parts that run before any branch is chosen.
func statementRollsBack(
	pass *analysis.Pass,
	statement ast.Stmt,
	transactionObject types.Object,
	transaction Transaction,
) bool {
	rollsBack := func(expression ast.Expr) bool {
		return expressionRollsBack(pass, expression, transactionObject, transaction)
	}
	switch statement := statement.(type) {
	case *ast.ExprStmt:
		return rollsBack(statement.X)
	case *ast.AssignStmt:
		for _, value := range statement.Rhs {
			if rollsBack(value) {
				return true
			}
		}
		return false
	case *ast.IfStmt:
		if statement.Init != nil &&
			statementRollsBack(pass, statement.Init, transactionObject, transaction) {
			return true
		}
		return rollsBack(statement.Cond)
	default:
		return false
	}
}

// expressionRollsBack reports whether evaluating expression always evaluates
// the rollback call. Call arguments always run; the right operand of && and ||
// does not, and nested function literals are not called here.
func expressionRollsBack(
	pass *analysis.Pass,
	expression ast.Expr,
	transactionObject types.Object,
	transaction Transaction,
) bool {
	rollsBack := func(expression ast.Expr) bool {
		return expressionRollsBack(pass, expression, transactionObject, transaction)
	}
	// A constant expression, such as unsafe.Sizeof(tx.Rollback()), is never
	// evaluated at run time.
	if pass.TypesInfo.Types[expression].Value != nil {
		return false
	}
	switch expression := unparen(expression).(type) {
	case *ast.CallExpr:
		if isRollbackCall(pass, expression, transactionObject, transaction) {
			return true
		}
		for _, argument := range expression.Args {
			if rollsBack(argument) {
				return true
			}
		}
		return false
	case *ast.UnaryExpr:
		return rollsBack(expression.X)
	case *ast.BinaryExpr:
		if rollsBack(expression.X) {
			return true
		}
		if expression.Op == token.LAND || expression.Op == token.LOR {
			return false
		}
		return rollsBack(expression.Y)
	default:
		return false
	}
}

func isRollbackCall(
	pass *analysis.Pass,
	call *ast.CallExpr,
	transactionObject types.Object,
	transaction Transaction,
) bool {
	selector, ok := unparen(call.Fun).(*ast.SelectorExpr)
	if !ok {
		return false
	}
	if selector.Sel.Name != transaction.RollbackMethod {
		return false
	}
	receiver, ok := unparen(selector.X).(*ast.Ident)
	if !ok {
		return false
	}
	return pass.TypesInfo.Uses[receiver] == transactionObject
}

// canLeave reports whether statement may stop the literal before the next
// top-level statement runs: a return, a goto, or a call to panic or
// runtime.Goexit outside any nested function literal. Any function named
// panic counts, which can only report more.
func canLeave(pass *analysis.Pass, statement ast.Stmt) bool {
	leaves := false
	ast.Inspect(
		statement,
		func(node ast.Node) bool {
			switch node := node.(type) {
			case *ast.FuncLit:
				return false
			case *ast.ReturnStmt:
				leaves = true
			case *ast.BranchStmt:
				if node.Tok == token.GOTO {
					leaves = true
				}
			case *ast.CallExpr:
				if identifier, ok := unparen(node.Fun).(*ast.Ident);
					ok && identifier.Name == "panic" {
					leaves = true
				}
				if function, ok := calledObject(
					pass,
					unparen(node.Fun),
				).(*types.Func);
					ok &&
						function.Pkg() != nil &&
						function.Pkg().Path() == "runtime" &&
						function.Name() == "Goexit" {
					leaves = true
				}
			}
			return !leaves
		},
	)
	return leaves
}

func isTerminatingErrorGuard(
	pass *analysis.Pass,
	statement ast.Stmt,
	errorObject types.Object,
) bool {
	guard, ok := statement.(*ast.IfStmt)
	if !ok {
		return false
	}
	if guard.Init != nil {
		return false
	}
	if guard.Else != nil {
		return false
	}
	if !isNonNilCondition(pass, guard.Cond, errorObject) {
		return false
	}
	if len(guard.Body.List) == 0 {
		return false
	}
	switch final := guard.Body.List[len(guard.Body.List) - 1].(type) {
	case *ast.ReturnStmt:
		return true
	case *ast.BranchStmt:
		switch final.Tok {
		case token.BREAK, token.CONTINUE, token.GOTO:
			return true
		default:
			return false
		}
	default:
		return false
	}
}

func isNonNilCondition(pass *analysis.Pass, expression ast.Expr, errorObject types.Object) bool {
	binary, ok := unparen(expression).(*ast.BinaryExpr)
	if !ok {
		return false
	}
	if binary.Op != token.NEQ {
		return false
	}
	if isObjectAndNil(pass, binary.X, binary.Y, errorObject) {
		return true
	}
	return isObjectAndNil(pass, binary.Y, binary.X, errorObject)
}

func isObjectAndNil(
	pass *analysis.Pass,
	objectExpression ast.Expr,
	nilExpression ast.Expr,
	object types.Object,
) bool {
	identifier, ok := unparen(objectExpression).(*ast.Ident)
	if !ok {
		return false
	}
	if pass.TypesInfo.Uses[identifier] != object {
		return false
	}
	nilIdentifier, ok := unparen(nilExpression).(*ast.Ident)
	if !ok {
		return false
	}
	if nilIdentifier.Name != "nil" {
		return false
	}
	return pass.TypesInfo.Uses[nilIdentifier] == types.Universe.Lookup("nil")
}

func isOwnershipReturn(
	pass *analysis.Pass,
	statement ast.Stmt,
	transactionObject types.Object,
) bool {
	returned, ok := statement.(*ast.ReturnStmt)
	if !ok {
		return false
	}
	for _, result := range returned.Results {
		identifier, ok := unparen(result).(*ast.Ident)
		if ok {
			if pass.TypesInfo.Uses[identifier] == transactionObject {
				return true
			}
		}
	}
	return false
}

func unparen(expression ast.Expr) ast.Expr {
	for {
		parenthesized, ok := expression.(*ast.ParenExpr)
		if !ok {
			return expression
		}
		expression = parenthesized.X
	}
}

func calledObject(pass *analysis.Pass, expression ast.Expr) types.Object {
	switch expression := expression.(type) {
	case *ast.IndexExpr:
		return calledObject(pass, expression.X)
	case *ast.IndexListExpr:
		return calledObject(pass, expression.X)
	case *ast.Ident:
		return pass.TypesInfo.Uses[expression]
	case *ast.SelectorExpr:
		return pass.TypesInfo.Uses[expression.Sel]
	default:
		return nil
	}
}

func functionSymbol(function *types.Func) string {
	symbol := function.Name()
	signature := function.Type().(*types.Signature)
	if signature.Recv() != nil {
		receiver := signature.Recv().Type()
		if pointer, ok := receiver.(*types.Pointer); ok {
			receiver = pointer.Elem()
		}
		if named, ok := receiver.(*types.Named); ok {
			symbol = named.Obj().Name() + "." + symbol
		}
	}
	return symbol
}

func exactPackage(packagePath string) bool {
	if packagePath == "" || packagePath == "." {
		return false
	}
	if strings.HasPrefix(packagePath, "/") || path.Clean(packagePath) != packagePath {
		return false
	}
	if strings.Contains(packagePath, "*") || strings.Contains(packagePath, "...") {
		return false
	}
	return true
}

func validSymbol(symbol string) bool {
	parts := strings.Split(symbol, ".")
	if len(parts) < 1 || len(parts) > 2 {
		return false
	}
	for _, part := range parts {
		if !token.IsIdentifier(part) || part == "_" {
			return false
		}
	}
	return true
}
