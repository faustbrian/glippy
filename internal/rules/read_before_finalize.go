package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
)

type readBeforeFinalizeRule struct{}

// NewReadBeforeFinalizeRule constructs the rule for buffer reads evaluated
// before the writer that fills the buffer is finalized in the same
// statement.
func NewReadBeforeFinalizeRule() Rule {
	return readBeforeFinalizeRule{}
}

func (readBeforeFinalizeRule) Metadata() Metadata {
	return Metadata{
		ID: "read-before-finalize",
		Summary: "detects buffer reads evaluated before the writer filling the buffer is closed or flushed",
		Documentation: "Go evaluates the function and method calls in a return statement, an assignment, a declaration, a call's arguments, or a composite literal in source order. In return buf.Bytes(), w.Close(), where w was created over buf, buf.Bytes() runs before Close writes its trailer or flushes its pending output into buf, so the caller gets truncated data: a gzip stream without its footer, a bufio writer without its last buffered bytes, or a zip archive without its central directory. Close or flush the writer first and read the buffer afterwards.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFuncDecl, NodeFuncLit},
		Categories: []Category{CategoryCorrectness, CategorySuspicious},
		KnownLimitations: []string{
			"A writer counts as filling a buffer when it is assigned, earlier in the same function, the result of a call that takes the buffer variable or its address as an argument for a parameter with a Write method; readers built over a buffer do not count, and writers built in other functions, stored in fields, or wrapped more than once are not followed.",
			"The buffer must be a local bytes.Buffer or strings.Builder variable, or a pointer to one, and the read a direct Bytes, String, or Len call on it.",
			"Only operands of one return statement, assignment, var declaration, call argument list, or composite literal are compared; a read in an earlier statement is not reported.",
			"No fix is offered because reordering may change how the finalize error is handled.",
		},
		Examples: []Example{
			{
				Title: "Close the writer before reading the buffer",
				Incorrect: "var buf bytes.Buffer\nzw := gzip.NewWriter(&buf)\nzw.Write(data)\nreturn buf.Bytes(), zw.Close()",
				Correct: "var buf bytes.Buffer\nzw := gzip.NewWriter(&buf)\nzw.Write(data)\nif err := zw.Close(); err != nil {\n\treturn nil, err\n}\nreturn buf.Bytes(), nil",
			},
		},
	}
}

func (readBeforeFinalizeRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	if ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf("read-before-finalize requires type information")
	}
	var body *ast.BlockStmt
	switch function := node.(type) {
	case *ast.FuncDecl:
		body = function.Body
	case *ast.FuncLit:
		body = function.Body
	default:
		return nil, fmt.Errorf(
			"read-before-finalize requires a function declaration or literal",
		)
	}
	if body == nil {
		return nil, nil
	}
	checker := finalizeOrderChecker{
		info: ctx.Info(),
		writers: make(map[types.Object][]writerBinding),
	}
	checker.collectWriters(body)
	if len(checker.writers) == 0 {
		return nil, nil
	}
	findings := make([]Finding, 0)
	reported := make(map[ast.Node]bool)
	var walkErr error
	ast.Inspect(
		body,
		func(child ast.Node) bool {
			if walkErr != nil {
				return false
			}
			var operands []ast.Expr
			switch value := child.(type) {
			case *ast.FuncLit:
				return false
			case *ast.ReturnStmt:
				operands = value.Results
			case *ast.AssignStmt:
				operands = value.Rhs
			case *ast.ValueSpec:
				operands = value.Values
			case *ast.CallExpr:
				operands = value.Args
			case *ast.CompositeLit:
				for _, element := range value.Elts {
					if pair, ok := element.(*ast.KeyValueExpr); ok {
						element = pair.Value
					}
					operands = append(operands, element)
				}
			default:
				return true
			}
			for _, pair := range checker.misordered(operands) {
				if reported[pair.read] {
					continue
				}
				reported[pair.read] = true
				range_, err := ctx.Range(pair.read)
				if err != nil {
					walkErr = err
					return false
				}
				finalizeRange, err := ctx.Range(pair.finalize)
				if err != nil {
					walkErr = err
					return false
				}
				findings = append(
					findings,
					Finding{
						MessageKey: "read-before-finalize",
						Message: fmt.Sprintf(
							"%s is read before %s finishes writing into it",
							pair.buffer.Name(),
							pair.writer.Name(),
						),
						Range: range_,
						Label: "read here, before the writer finishes",
						Related: []Related{
							{
								Range: finalizeRange,
								Message: "writer finalized here, after the read",
								Label: "finalized here, after the read",
							},
						},
						Help: "close or flush the writer in an earlier statement, then read the buffer",
					},
				)
			}
			return true
		},
	)
	if walkErr != nil {
		return nil, walkErr
	}
	return findings, nil
}

type finalizeOrderChecker struct {
	info *types.Info
	// writers maps a writer variable to the buffers it is assigned to fill,
	// in source order.
	writers map[types.Object][]writerBinding
}

type writerBinding struct {
	position token.Pos
	buffer types.Object
}

// bufferAt returns the buffer the writer fills at the position: the one from
// its last assignment before the position, or nil when that assignment did
// not wrap a buffer or there is none.
func (c *finalizeOrderChecker) bufferAt(writer types.Object, position token.Pos) types.Object {
	var buffer types.Object
	for _, binding := range c.writers[writer] {
		if binding.position < position {
			buffer = binding.buffer
		}
	}
	return buffer
}

type misorderedRead struct {
	read ast.Expr
	finalize ast.Expr
	buffer types.Object
	writer types.Object
}

// collectWriters records local variables assigned the result of a call that
// takes a local buffer or its address, outside nested function literals.
func (c *finalizeOrderChecker) collectWriters(body *ast.BlockStmt) {
	record := func(name ast.Expr, value ast.Expr) {
		identifier, _ := ast.Unparen(name).(*ast.Ident)
		if identifier == nil {
			return
		}
		writer := c.info.ObjectOf(identifier)
		if writer == nil {
			return
		}
		buffer := c.wrappedBuffer(value)
		if buffer == nil && len(c.writers[writer]) == 0 {
			return
		}
		// A reassignment that wraps no buffer ends the earlier binding.
		c.writers[writer] = append(
			c.writers[writer],
			writerBinding{position: identifier.Pos(), buffer: buffer},
		)
	}
	ast.Inspect(
		body,
		func(child ast.Node) bool {
			switch value := child.(type) {
			case *ast.FuncLit:
				return false
			case *ast.AssignStmt:
				if len(value.Lhs) >= 1 && len(value.Rhs) == 1 {
					record(value.Lhs[0], value.Rhs[0])
				}
			case *ast.ValueSpec:
				if len(value.Names) >= 1 && len(value.Values) == 1 {
					record(value.Names[0], value.Values[0])
				}
			}
			return true
		},
	)
}

// wrappedBuffer returns the local buffer that a constructor call writes
// into: an argument naming the buffer or its address, passed for a parameter
// whose type has a Write method.
func (c *finalizeOrderChecker) wrappedBuffer(value ast.Expr) types.Object {
	call, _ := ast.Unparen(value).(*ast.CallExpr)
	if call == nil {
		return nil
	}
	signature, _ := c.info.TypeOf(call.Fun).(*types.Signature)
	if signature == nil {
		return nil
	}
	for index, argument := range call.Args {
		parameter := parameterType(signature, index)
		if parameter == nil || !hasWriteMethod(parameter) {
			continue
		}
		argument = ast.Unparen(argument)
		if address, ok := argument.(*ast.UnaryExpr); ok && address.Op == token.AND {
			argument = ast.Unparen(address.X)
		}
		if buffer := c.bufferObject(argument); buffer != nil {
			return buffer
		}
	}
	return nil
}

// parameterType returns the type of the parameter that receives the
// argument at index, using the element type for a variadic parameter.
func parameterType(signature *types.Signature, index int) types.Type {
	parameters := signature.Params()
	if parameters.Len() == 0 {
		return nil
	}
	if signature.Variadic() && index >= parameters.Len() - 1 {
		slice, _ := parameters.At(parameters.Len() - 1).Type().(*types.Slice)
		if slice == nil {
			return nil
		}
		return slice.Elem()
	}
	if index >= parameters.Len() {
		return nil
	}
	return parameters.At(index).Type()
}

func hasWriteMethod(type_ types.Type) bool {
	object, _, _ := types.LookupFieldOrMethod(type_, true, nil, "Write")
	_, method := object.(*types.Func)
	return method
}

// bufferObject returns the local variable when the expression names a
// bytes.Buffer or strings.Builder variable or a pointer to one.
func (c *finalizeOrderChecker) bufferObject(expression ast.Expr) types.Object {
	identifier, _ := expression.(*ast.Ident)
	if identifier == nil {
		return nil
	}
	variable, _ := c.info.ObjectOf(identifier).(*types.Var)
	if variable == nil ||
		variable.IsField() ||
		variable.Pkg() == nil ||
		variable.Parent() == variable.Pkg().Scope() {
		return nil
	}
	if !isNamedReceiver(variable.Type(), "bytes", "Buffer") &&
		!isNamedReceiver(variable.Type(), "strings", "Builder") {
		return nil
	}
	return variable
}

// misordered returns each buffer read in an operand that comes before an
// operand finalizing a writer of the same buffer.
func (c *finalizeOrderChecker) misordered(operands []ast.Expr) []misorderedRead {
	var pairs []misorderedRead
	for index, operand := range operands {
		for _, read := range c.bufferReads(operand) {
			buffer := c.bufferObject(read.receiver)
			for _, later := range operands[index + 1:] {
				for _, finalize := range c.finalizers(later) {
					if buffer != nil &&
						c.bufferAt(finalize.writer, finalize.call.Pos()) ==
							buffer {
						pairs = append(
							pairs,
							misorderedRead{
								read: read.call,
								finalize: finalize.call,
								buffer: buffer,
								writer: finalize.writer,
							},
						)
					}
				}
			}
		}
	}
	return pairs
}

type bufferRead struct {
	call *ast.CallExpr
	receiver ast.Expr
}

// bufferReads returns Bytes, String, and Len calls on local buffers in the
// expression, outside nested function literals.
func (c *finalizeOrderChecker) bufferReads(expression ast.Expr) []bufferRead {
	var reads []bufferRead
	ast.Inspect(
		expression,
		func(child ast.Node) bool {
			switch value := child.(type) {
			case *ast.FuncLit:
				return false
			case *ast.CallExpr:
				selector, _ := ast.Unparen(value.Fun).(*ast.SelectorExpr)
				if selector == nil || len(value.Args) != 0 {
					return true
				}
				switch selector.Sel.Name {
				case "Bytes", "String", "Len":
				default:
					return true
				}
				receiver := ast.Unparen(selector.X)
				if c.bufferObject(receiver) != nil &&
					c.info.Selections[selector] != nil {
					reads = append(
						reads,
						bufferRead{call: value, receiver: receiver},
					)
				}
			}
			return true
		},
	)
	return reads
}

type writerFinalize struct {
	call *ast.CallExpr
	writer types.Object
}

// finalizers returns Close and Flush calls on recorded writers in the
// expression, outside nested function literals.
func (c *finalizeOrderChecker) finalizers(expression ast.Expr) []writerFinalize {
	var calls []writerFinalize
	ast.Inspect(
		expression,
		func(child ast.Node) bool {
			switch value := child.(type) {
			case *ast.FuncLit:
				return false
			case *ast.CallExpr:
				selector, _ := ast.Unparen(value.Fun).(*ast.SelectorExpr)
				if selector == nil ||
					(selector.Sel.Name != "Close" &&
						selector.Sel.Name != "Flush") {
					return true
				}
				identifier, _ := ast.Unparen(selector.X).(*ast.Ident)
				if identifier == nil {
					return true
				}
				writer := c.info.ObjectOf(identifier)
				if len(c.writers[writer]) != 0 &&
					c.info.Selections[selector] != nil {
					calls = append(
						calls,
						writerFinalize{call: value, writer: writer},
					)
				}
			}
			return true
		},
	)
	return calls
}
