package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"strings"
)

type unboundedBodyReadRule struct{}

type decompressionWithoutLimitRule struct{}

// NewUnboundedBodyReadRule constructs the rule for HTTP bodies read into
// memory without a size limit.
func NewUnboundedBodyReadRule() Rule {
	return unboundedBodyReadRule{}
}

// NewDecompressionWithoutLimitRule constructs the rule for decompressed
// streams read without a size limit.
func NewDecompressionWithoutLimitRule() Rule {
	return decompressionWithoutLimitRule{}
}

func (unboundedBodyReadRule) Metadata() Metadata {
	return Metadata{
		ID: "unbounded-body-read",
		Summary: "detects HTTP bodies read into memory without a size limit",
		Documentation: "io.ReadAll, a JSON or XML decoder, or io.Copy keeps reading an HTTP body until it ends. A client that sends, or a server that returns, a body of gigabytes makes the process allocate all of it, and a few such requests exhaust memory. Wrap a request body with http.MaxBytesReader, or any body with io.LimitReader, before reading it. The rule reports a read of an *http.Request or *http.Response Body field when the function has not assigned a new value to that Body field before the read. It is a restriction rule because a limit applied by middleware or by the caller is not visible here.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFile},
		Categories: []Category{CategorySafety, CategoryPerformance},
		KnownLimitations: []string{
			"Reads are io.ReadAll, ioutil.ReadAll, json.NewDecoder, xml.NewDecoder, bytes.Buffer.ReadFrom, and io.Copy or io.CopyBuffer to any destination except io.Discard, applied directly to a Body field. Draining a body into io.Discard before closing it is not reported.",
			"Any assignment to the same variable's Body field earlier in the function counts as a limit, as in request.Body = http.MaxBytesReader(writer, request.Body, limit); the assigned value is not checked and paths are not distinguished.",
			"A limit applied by middleware, by a caller, or by a server-wide setting is not visible, and a body copied into another variable first is not followed. Suppress a reviewed read with a reason.",
			"Test files, generated files and packages with type errors are excluded; tests read bodies from servers and fixtures they control.",
		},
		Examples: []Example{
			{
				Title: "Limit the request body",
				Incorrect: "func handle(writer http.ResponseWriter, request *http.Request) {\n\tvar input Input\n\t_ = json.NewDecoder(request.Body).Decode(&input)\n}",
				Correct: "func handle(writer http.ResponseWriter, request *http.Request) {\n\trequest.Body = http.MaxBytesReader(writer, request.Body, 1<<20)\n\tvar input Input\n\t_ = json.NewDecoder(request.Body).Decode(&input)\n}",
			},
		},
	}
}

func (decompressionWithoutLimitRule) Metadata() Metadata {
	return Metadata{
		ID: "decompression-without-limit",
		Summary: "detects decompressed streams read without a size limit",
		Documentation: "A few kilobytes of gzip, zlib, flate, bzip2 or LZW input can expand into gigabytes. Reading a decompressor to the end with io.Copy, io.ReadAll or a decoder lets the input choose how much memory or disk the process uses. Wrap the decompressor with io.LimitReader and treat reaching the limit as an error. gosec reports the io.Copy form as G110. It is a restriction rule because decompressing trusted data, such as an embedded asset, is not wrong.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFile},
		Categories: []Category{CategorySafety, CategoryPerformance},
		KnownLimitations: []string{
			"Decompressors are the results of compress/gzip, compress/zlib, compress/flate, compress/bzip2 and compress/lzw NewReader functions, used directly or through a local variable assigned once from the constructor in the same function.",
			"Reads are io.Copy and io.CopyBuffer to any destination except io.Discard, io.ReadAll, ioutil.ReadAll, json.NewDecoder, xml.NewDecoder and bytes.Buffer.ReadFrom applied directly to the decompressor; a decompressor passed to a helper, stored in a field or wrapped by another reader is not followed.",
			"The source of the compressed data is not checked, so trusted input such as an embedded asset is reported too.",
			"Test files, generated files and packages with type errors are excluded; tests read bodies from servers and fixtures they control.",
		},
		Examples: []Example{
			{
				Title: "Limit the decompressed size",
				Incorrect: "reader, err := gzip.NewReader(body)\nif err != nil { return err }\n_, err = io.Copy(file, reader)",
				Correct: "reader, err := gzip.NewReader(body)\nif err != nil { return err }\n_, err = io.Copy(file, io.LimitReader(reader, maxBytes))",
			},
		},
	}
}

func (unboundedBodyReadRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	file, _ := node.(*ast.File)
	if ctx == nil || ctx.Info() == nil || file == nil {
		return nil, fmt.Errorf("unbounded-body-read requires a file and type information")
	}
	if strings.HasSuffix(ctx.File().Path(), "_test.go") {
		return nil, nil
	}
	info := ctx.Info()
	findings := make([]Finding, 0)
	var failure error
	forEachBodyOfFile(
		file,
		func(body *ast.BlockStmt) {
			limited := limitedBodyAssignments(info, body)
			inspectBodyCalls(
				body,
				func(call *ast.CallExpr) {
					if failure != nil {
						return
					}
					reader, sink := unboundedReadSink(info, call)
					base, kind := httpBodyField(info, reader)
					if base == nil || limitedBefore(limited[base], call.Pos()) {
						return
					}
					range_, err := ctx.Range(call)
					if err != nil {
						failure = err
						return
					}
					findings = append(
						findings,
						Finding{
							MessageKey: "unbounded-body-read",
							Message: fmt.Sprintf(
								"%s reads the whole %s body without a size limit",
								sink,
								kind,
							),
							Range: range_,
							Help: "wrap the body with http.MaxBytesReader or io.LimitReader before reading it",
						},
					)
				},
			)
		},
	)
	if failure != nil {
		return nil, failure
	}
	return findings, nil
}

func (decompressionWithoutLimitRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	file, _ := node.(*ast.File)
	if ctx == nil || ctx.Info() == nil || file == nil {
		return nil, fmt.Errorf(
			"decompression-without-limit requires a file and type information",
		)
	}
	if strings.HasSuffix(ctx.File().Path(), "_test.go") {
		return nil, nil
	}
	info := ctx.Info()
	findings := make([]Finding, 0)
	var failure error
	forEachBodyOfFile(
		file,
		func(body *ast.BlockStmt) {
			decompressors := decompressorVariables(info, body)
			inspectBodyCalls(
				body,
				func(call *ast.CallExpr) {
					if failure != nil {
						return
					}
					reader, sink := unboundedReadSink(info, call)
					if reader == nil {
						return
					}
					format := ""
					if inline, ok := ast.Unparen(reader).(*ast.CallExpr); ok {
						format = decompressorConstructor(info, inline)
					} else if object := directObject(info, reader);
						object != nil {
						format = decompressors[object]
					}
					if format == "" {
						return
					}
					range_, err := ctx.Range(call)
					if err != nil {
						failure = err
						return
					}
					findings = append(
						findings,
						Finding{
							MessageKey: "decompression-without-limit",
							Message: fmt.Sprintf(
								"%s reads a %s stream to the end without a size limit",
								sink,
								format,
							),
							Range: range_,
							Help: "wrap the decompressor with io.LimitReader and treat reaching the limit as an error",
						},
					)
				},
			)
		},
	)
	if failure != nil {
		return nil, failure
	}
	return findings, nil
}

// forEachBodyOfFile calls visit for every function declaration and
// function literal body in the file.
func forEachBodyOfFile(file *ast.File, visit func(*ast.BlockStmt)) {
	ast.Inspect(
		file,
		func(node ast.Node) bool {
			switch function := node.(type) {
			case *ast.FuncDecl:
				if function.Body != nil {
					visit(function.Body)
				}
			case *ast.FuncLit:
				visit(function.Body)
			}
			return true
		},
	)
}

// inspectBodyCalls calls visit for every call in the body outside nested
// function literals, which are visited as bodies of their own.
func inspectBodyCalls(body *ast.BlockStmt, visit func(*ast.CallExpr)) {
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			if _, nested := node.(*ast.FuncLit); nested {
				return false
			}
			if call, ok := node.(*ast.CallExpr); ok {
				visit(call)
			}
			return true
		},
	)
}

// unboundedReadSink returns the reader a call consumes to the end and the
// call's name, or nil when the call is not such a read.
func unboundedReadSink(info *types.Info, call *ast.CallExpr) (ast.Expr, string) {
	callee := staticCalleeFunc(info, call)
	if callee == nil || callee.Pkg() == nil {
		return nil, ""
	}
	signature, _ := callee.Type().(*types.Signature)
	if signature == nil {
		return nil, ""
	}
	path := callee.Pkg().Path()
	name := callee.Name()
	if signature.Recv() == nil {
		switch {
		case (path == "io" || path == "io/ioutil") &&
			name == "ReadAll" &&
			len(call.Args) == 1:
			return call.Args[0], callee.Pkg().Name() + ".ReadAll"
		case (path == "encoding/json" || path == "encoding/xml") &&
			name == "NewDecoder" &&
			len(call.Args) == 1:
			return call.Args[0], callee.Pkg().Name() + ".NewDecoder"
		case path == "io" &&
			(name == "Copy" || name == "CopyBuffer") &&
			len(call.Args) >= 2:
			if destination, _ := ast.Unparen(call.Args[0]).(*ast.SelectorExpr);
				destination != nil && destination.Sel.Name == "Discard" {
				if variable, _ := info.ObjectOf(destination.Sel).(*types.Var);
					variable != nil &&
						variable.Pkg() != nil &&
						variable.Pkg().Path() == "io" {
					return nil, ""
				}
			}
			return call.Args[1], "io." + name
		}
		return nil, ""
	}
	if path == "bytes" &&
		name == "ReadFrom" &&
		len(call.Args) == 1 &&
		namedReceiver(signature.Recv().Type(), "bytes", "Buffer") {
		return call.Args[0], "bytes.Buffer.ReadFrom"
	}
	return nil, ""
}

func staticCalleeFunc(info *types.Info, call *ast.CallExpr) *types.Func {
	switch callee := ast.Unparen(call.Fun).(type) {
	case *ast.SelectorExpr:
		function, _ := info.ObjectOf(callee.Sel).(*types.Func)
		return function
	case *ast.Ident:
		function, _ := info.ObjectOf(callee).(*types.Func)
		return function
	}
	return nil
}

// httpBodyField returns the variable whose Body field the expression reads
// and "request" or "response", or nil when the expression is not a Body
// field of an http.Request or http.Response variable.
func httpBodyField(info *types.Info, expression ast.Expr) (types.Object, string) {
	if expression == nil {
		return nil, ""
	}
	selector, _ := ast.Unparen(expression).(*ast.SelectorExpr)
	if selector == nil || selector.Sel.Name != "Body" {
		return nil, ""
	}
	base := directObject(info, selector.X)
	if base == nil {
		return nil, ""
	}
	switch {
	case namedReceiver(info.TypeOf(selector.X), "net/http", "Request"):
		return base, "request"
	case namedReceiver(info.TypeOf(selector.X), "net/http", "Response"):
		return base, "response"
	}
	return nil, ""
}

// limitedBodyAssignments returns, for each variable, the positions where
// the body assigns its Body field.
func limitedBodyAssignments(info *types.Info, body *ast.BlockStmt) map[types.Object][]token.Pos {
	result := make(map[types.Object][]token.Pos)
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			if _, nested := node.(*ast.FuncLit); nested {
				return false
			}
			assignment, ok := node.(*ast.AssignStmt)
			if !ok {
				return true
			}
			for _, target := range assignment.Lhs {
				if base, _ := httpBodyField(info, target); base != nil {
					result[base] = append(result[base], assignment.End())
				}
			}
			return true
		},
	)
	return result
}

func limitedBefore(assignments []token.Pos, position token.Pos) bool {
	for _, assigned := range assignments {
		if assigned <= position {
			return true
		}
	}
	return false
}

// decompressorVariables returns local variables assigned once from a
// decompressor constructor in the body, with the compression format.
func decompressorVariables(info *types.Info, body *ast.BlockStmt) map[types.Object]string {
	formats := make(map[types.Object]string)
	assignments := make(map[types.Object]int)
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			if _, nested := node.(*ast.FuncLit); nested {
				return false
			}
			var targets []ast.Expr
			var values []ast.Expr
			switch statement := node.(type) {
			case *ast.AssignStmt:
				targets, values = statement.Lhs, statement.Rhs
			case *ast.ValueSpec:
				for _, name := range statement.Names {
					targets = append(targets, name)
				}
				values = statement.Values
			default:
				return true
			}
			for _, target := range targets {
				if object := directObject(info, target); object != nil {
					assignments[object]++
				}
			}
			if len(values) != 1 || len(targets) == 0 {
				return true
			}
			call, _ := ast.Unparen(values[0]).(*ast.CallExpr)
			if call == nil {
				return true
			}
			if format := decompressorConstructor(info, call); format != "" {
				if object := directObject(info, targets[0]); object != nil {
					formats[object] = format
				}
			}
			return true
		},
	)
	for object := range formats {
		if assignments[object] != 1 {
			delete(formats, object)
		}
	}
	return formats
}

// decompressorConstructor returns the compression format a call constructs
// a decompressing reader for, or an empty string.
func decompressorConstructor(info *types.Info, call *ast.CallExpr) string {
	callee := staticCalleeFunc(info, call)
	if callee == nil || callee.Pkg() == nil {
		return ""
	}
	signature, _ := callee.Type().(*types.Signature)
	if signature == nil || signature.Recv() != nil {
		return ""
	}
	switch callee.Pkg().Path() {
	case "compress/gzip", "compress/bzip2", "compress/lzw":
		if callee.Name() == "NewReader" {
			return callee.Pkg().Name()
		}
	case "compress/zlib", "compress/flate":
		if callee.Name() == "NewReader" || callee.Name() == "NewReaderDict" {
			return callee.Pkg().Name()
		}
	}
	return ""
}
