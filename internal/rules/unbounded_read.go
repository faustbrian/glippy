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

type decompressedRequestBodyWithoutLimitRule struct{}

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

// NewDecompressedRequestBodyWithoutLimitRule constructs the rule for
// decompressed request bodies read without a size limit.
func NewDecompressedRequestBodyWithoutLimitRule() Rule {
	return decompressedRequestBodyWithoutLimitRule{}
}

const decompressorKnownLimitation = "Decompressors are the results of compress/gzip, compress/zlib, compress/flate, compress/bzip2 and compress/lzw NewReader functions, zlib and flate NewReaderDict, and archive/zip File.Open and Reader.Open, used directly, through bufio, NopCloser and TeeReader wrappers, or through a local variable assigned once in the same function. Third-party decompressors such as github.com/klauspost/compress, github.com/andybalholm/brotli and github.com/ulikunitz/xz are not recognized, and archive/tar readers are not decompressors."

const unboundedReadKnownLimitation = "Reads are io.ReadAll, ioutil.ReadAll, json.NewDecoder, xml.NewDecoder, bytes.Buffer.ReadFrom, and io.Copy or io.CopyBuffer to any destination except io.Discard and an http.ResponseWriter, which streams. A reader wrapped by io.LimitReader, http.MaxBytesReader or an &io.LimitedReader literal is limited; bufio readers, io.NopCloser and io.TeeReader are looked through."

func (unboundedBodyReadRule) Metadata() Metadata {
	return Metadata{
		ID: "unbounded-body-read",
		Summary: "detects HTTP bodies read without a size limit",
		Documentation: "io.ReadAll, a JSON or XML decoder, or io.Copy keeps reading an HTTP body until it ends. A client that sends, or a server that returns, a body of gigabytes makes the process allocate or write all of it, and a few such requests exhaust memory or disk. Wrap a request body with http.MaxBytesReader, or any body with io.LimitReader, before reading it. The rule reports a read of the Body field of an *http.Request or *http.Response, reached through a variable and any field path such as c.Request.Body, when no assignment to that same Body field comes before the read in the function or in an enclosing function before the function literal. It is a restriction rule because a limit applied by middleware or by the caller is not visible here.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFile},
		Categories: []Category{CategorySafety, CategoryPerformance},
		KnownLimitations: []string{
			unboundedReadKnownLimitation,
			"Any assignment to the same Body field earlier in the function counts as a limit, as in request.Body = http.MaxBytesReader(writer, request.Body, limit); the assigned value is not checked and paths are not distinguished.",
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
		Documentation: "A few kilobytes of gzip, zlib, flate, bzip2, LZW or zip input can expand into gigabytes. Reading a decompressor to the end with io.Copy, io.ReadAll or a decoder lets the input choose how much memory or disk the process uses. Wrap the decompressor with io.LimitReader and treat reaching the limit as an error. gosec reports io.Copy from compress, archive/zip and archive/tar readers as G110. It is a restriction rule because decompressing trusted data, such as an embedded asset, is not wrong; a decompressed request body is reported by decompressed-request-body-without-limit instead.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFile},
		Categories: []Category{CategorySafety, CategoryPerformance},
		KnownLimitations: []string{
			decompressorKnownLimitation,
			unboundedReadKnownLimitation,
			"A decompressor passed to a helper or stored in a field is not followed.",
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

func (decompressedRequestBodyWithoutLimitRule) Metadata() Metadata {
	return Metadata{
		ID: "decompressed-request-body-without-limit",
		Summary: "detects decompressed request bodies read without a size limit",
		Documentation: "A client controls a request body completely, so a gzip, zlib, flate, bzip2 or LZW request body of a few kilobytes can expand into gigabytes when the handler reads the decompressor to the end. Limiting the compressed body with http.MaxBytesReader does not bound the decompressed output. Wrap the decompressor with io.LimitReader and treat reaching the limit as an error. The rule reports a decompressor whose source is the Body field of an *http.Request, read directly or through a local variable assigned once from it, whatever wrappers or limits sit between them, when its output is read without a limit.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFile},
		Categories: []Category{CategorySafety, CategorySuspicious},
		KnownLimitations: []string{
			decompressorKnownLimitation,
			unboundedReadKnownLimitation,
			"Response bodies are not covered: a request-built URL does not make the server untrusted, and proving that a host is controlled by the client needs taint tracking across functions.",
			"Test files, generated files and packages with type errors are excluded.",
		},
		Examples: []Example{
			{
				Title: "Limit the decompressed request body",
				Incorrect: "reader, err := gzip.NewReader(request.Body)\nif err != nil { return err }\nreturn json.NewDecoder(reader).Decode(&input)",
				Correct: "reader, err := gzip.NewReader(request.Body)\nif err != nil { return err }\nreturn json.NewDecoder(io.LimitReader(reader, maxBytes)).Decode(&input)",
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
	assignments := bodyFieldAssignments(info, file)
	findings := make([]Finding, 0)
	var failure error
	inspectWithFunctions(
		file,
		func(call *ast.CallExpr, functions []ast.Node) {
			if failure != nil {
				return
			}
			reader, sink := unboundedReadSink(info, call)
			if reader == nil {
				return
			}
			reader, limited := unwrapReader(info, reader, false)
			if limited {
				return
			}
			key, kind := httpBodyFieldKey(info, reader)
			if key == "" || assignedBefore(assignments[key], functions, call.Pos()) {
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
	if failure != nil {
		return nil, failure
	}
	return findings, nil
}

func (decompressionWithoutLimitRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	return decompressionFindings(ctx, node, "decompression-without-limit", false)
}

func (decompressedRequestBodyWithoutLimitRule) RunTypes(
	ctx *TypesContext,
	node ast.Node,
) ([]Finding, error) {
	return decompressionFindings(ctx, node, "decompressed-request-body-without-limit", true)
}

// decompressionFindings reports unlimited reads of decompressors, either
// those whose source is a request body or all the others.
func decompressionFindings(
	ctx *TypesContext,
	node ast.Node,
	ruleID string,
	requestOnly bool,
) ([]Finding, error) {
	file, _ := node.(*ast.File)
	if ctx == nil || ctx.Info() == nil || file == nil {
		return nil, fmt.Errorf("%s requires a file and type information", ruleID)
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
			assigned := onceAssignedValues(info, body)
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
					reader, limited := resolveReader(
						info,
						reader,
						assigned,
						false,
					)
					if limited {
						return
					}
					constructor, _ := ast.Unparen(reader).(*ast.CallExpr)
					if constructor == nil {
						return
					}
					format, source := decompressorConstructor(info, constructor)
					if format == "" {
						return
					}
					fromRequest := false
					if source != nil {
						root, _ := resolveReader(
							info,
							source,
							assigned,
							true,
						)
						_, kind := httpBodyFieldKey(info, root)
						fromRequest = kind == "request"
					}
					if fromRequest != requestOnly {
						return
					}
					range_, err := ctx.Range(call)
					if err != nil {
						failure = err
						return
					}
					message := fmt.Sprintf(
						"%s reads a %s stream to the end without a size limit",
						sink,
						format,
					)
					if requestOnly {
						message = fmt.Sprintf(
							"%s reads a %s-compressed request body to the end without a size limit",
							sink,
							format,
						)
					}
					findings = append(
						findings,
						Finding{
							MessageKey: ruleID,
							Message: message,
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

// inspectWithFunctions calls visit for every call in the file with the
// enclosing function declarations and literals, outermost first.
func inspectWithFunctions(file *ast.File, visit func(*ast.CallExpr, []ast.Node)) {
	var functions []ast.Node
	var stack []ast.Node
	ast.Inspect(
		file,
		func(node ast.Node) bool {
			if node == nil {
				popped := stack[len(stack) - 1]
				stack = stack[:len(stack) - 1]
				switch popped.(type) {
				case *ast.FuncDecl, *ast.FuncLit:
					functions = functions[:len(functions) - 1]
				}
				return true
			}
			stack = append(stack, node)
			switch value := node.(type) {
			case *ast.FuncDecl, *ast.FuncLit:
				functions = append(functions, value)
			case *ast.CallExpr:
				visit(value, functions)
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
			if streamingDestination(info, call.Args[0]) {
				return nil, ""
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

// streamingDestination reports whether a copy destination holds nothing:
// io.Discard, or an http.ResponseWriter, which streams to the client.
func streamingDestination(info *types.Info, destination ast.Expr) bool {
	if selector, _ := ast.Unparen(destination).(*ast.SelectorExpr); selector != nil {
		if variable, _ := info.ObjectOf(selector.Sel).(*types.Var);
			variable != nil &&
				variable.Pkg() != nil &&
				variable.Pkg().Path() == "io" &&
				variable.Name() == "Discard" {
			return true
		}
	}
	return namedReceiver(info.TypeOf(destination), "net/http", "ResponseWriter")
}

// unwrapReader looks through bufio readers, io.NopCloser and io.TeeReader.
// It stops at io.LimitReader, http.MaxBytesReader or an &io.LimitedReader
// literal and reports the reader as limited, unless throughLimits is set, in
// which case it looks through them too.
func unwrapReader(info *types.Info, reader ast.Expr, throughLimits bool) (ast.Expr, bool) {
	for {
		expression := ast.Unparen(reader)
		if unary, ok := expression.(*ast.UnaryExpr); ok && unary.Op == token.AND {
			if literal, ok := ast.Unparen(unary.X).(*ast.CompositeLit);
				ok && namedReceiver(info.TypeOf(literal), "io", "LimitedReader") {
				if !throughLimits {
					return reader, true
				}
				var inner ast.Expr
				for _, element := range literal.Elts {
					if pair, ok := element.(*ast.KeyValueExpr); ok {
						if key, ok := pair.Key.(*ast.Ident);
							ok && key.Name == "R" {
							inner = pair.Value
						}
					}
				}
				if inner == nil {
					return reader, false
				}
				reader = inner
				continue
			}
			return reader, false
		}
		call, _ := expression.(*ast.CallExpr)
		if call == nil || len(call.Args) == 0 {
			return reader, false
		}
		callee := staticCalleeFunc(info, call)
		if callee == nil || callee.Pkg() == nil {
			return reader, false
		}
		switch callee.Pkg().Path() + "." + callee.Name() {
		case "bufio.NewReader",
			"bufio.NewReaderSize",
			"io.NopCloser",
			"io/ioutil.NopCloser",
			"io.TeeReader":
			reader = call.Args[0]
		case "io.LimitReader":
			if !throughLimits {
				return reader, true
			}
			reader = call.Args[0]
		case "net/http.MaxBytesReader":
			if !throughLimits {
				return reader, true
			}
			if len(call.Args) < 2 {
				return reader, false
			}
			reader = call.Args[1]
		default:
			return reader, false
		}
	}
}

// resolveReader unwraps a reader and follows local variables assigned once,
// up to a small depth, and reports whether a limit was found on the way.
func resolveReader(
	info *types.Info,
	reader ast.Expr,
	assigned map[types.Object]ast.Expr,
	throughLimits bool,
) (ast.Expr, bool) {
	for range 8 {
		var limited bool
		reader, limited = unwrapReader(info, reader, throughLimits)
		if limited {
			return reader, true
		}
		object := directObject(info, reader)
		if object == nil || assigned[object] == nil {
			return reader, false
		}
		reader = assigned[object]
	}
	return reader, false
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

// httpBodyFieldKey returns a key naming the root variable and field path of
// a Body field of an http.Request or http.Response, such as "request.Body"
// or "c.Request.Body", with "request" or "response", or an empty key.
func httpBodyFieldKey(info *types.Info, expression ast.Expr) (string, string) {
	if expression == nil {
		return "", ""
	}
	selector, _ := ast.Unparen(expression).(*ast.SelectorExpr)
	if selector == nil || selector.Sel.Name != "Body" {
		return "", ""
	}
	owner := info.TypeOf(selector.X)
	if selection := info.Selections[selector]; selection != nil {
		owner = fieldOwner(selection)
	}
	kind := ""
	switch {
	case namedReceiver(owner, "net/http", "Request"):
		kind = "request"
	case namedReceiver(owner, "net/http", "Response"):
		kind = "response"
	default:
		return "", ""
	}
	path, ok := fieldPathKey(info, selector)
	if !ok {
		return "", ""
	}
	return path, kind
}

// fieldPathKey names a selector chain of field selections rooted at a
// variable, using the root object's identity and the field names.
func fieldPathKey(info *types.Info, expression ast.Expr) (string, bool) {
	switch value := ast.Unparen(expression).(type) {
	case *ast.Ident:
		object, _ := info.ObjectOf(value).(*types.Var)
		if object == nil {
			return "", false
		}
		return fmt.Sprintf("%p", object), true
	case *ast.SelectorExpr:
		selection := info.Selections[value]
		if selection == nil || selection.Kind() != types.FieldVal {
			return "", false
		}
		prefix, ok := fieldPathKey(info, value.X)
		if !ok {
			return "", false
		}
		return prefix + embeddedFieldPath(selection) + "." + value.Sel.Name, true
	case *ast.StarExpr:
		return fieldPathKey(info, value.X)
	}
	return "", false
}

type bodyAssignment struct {
	end token.Pos
	owner ast.Node
}

// bodyFieldAssignments returns, for each Body field key, the assignments to
// it in the file with the function that makes each one.
func bodyFieldAssignments(info *types.Info, file *ast.File) map[string][]bodyAssignment {
	result := make(map[string][]bodyAssignment)
	var functions []ast.Node
	var stack []ast.Node
	ast.Inspect(
		file,
		func(node ast.Node) bool {
			if node == nil {
				popped := stack[len(stack) - 1]
				stack = stack[:len(stack) - 1]
				switch popped.(type) {
				case *ast.FuncDecl, *ast.FuncLit:
					functions = functions[:len(functions) - 1]
				}
				return true
			}
			stack = append(stack, node)
			switch value := node.(type) {
			case *ast.FuncDecl, *ast.FuncLit:
				functions = append(functions, value)
			case *ast.AssignStmt:
				if len(functions) == 0 {
					return true
				}
				for _, target := range value.Lhs {
					if key, _ := httpBodyFieldKey(info, target); key != "" {
						result[key] = append(
							result[key],
							bodyAssignment{
								end: value.End(),
								owner: functions[len(functions) -
									1],
							},
						)
					}
				}
			}
			return true
		},
	)
	return result
}

// assignedBefore reports whether an assignment in the read's own function
// ends before the read, or one in an enclosing function ends before the
// function literal that contains the read.
func assignedBefore(assignments []bodyAssignment, functions []ast.Node, position token.Pos) bool {
	for _, assignment := range assignments {
		for level, function := range functions {
			if function != assignment.owner {
				continue
			}
			limit := position
			if level + 1 < len(functions) {
				limit = functions[level + 1].Pos()
			}
			if assignment.end <= limit {
				return true
			}
		}
	}
	return false
}

// onceAssignedValues returns the value of each local variable the body
// assigns exactly once, counting only declarations that have values.
func onceAssignedValues(info *types.Info, body *ast.BlockStmt) map[types.Object]ast.Expr {
	values := make(map[types.Object]ast.Expr)
	counts := make(map[types.Object]int)
	nested := false
	var inspect func(ast.Node) bool
	inspect = func(node ast.Node) bool {
		if literal, ok := node.(*ast.FuncLit); ok {
			// Assignments inside a function literal to variables of the
			// enclosing body still count against those variables.
			saved := nested
			nested = true
			ast.Inspect(literal.Body, inspect)
			nested = saved
			return false
		}
		var targets []ast.Expr
		var rights []ast.Expr
		switch statement := node.(type) {
		case *ast.UnaryExpr:
			if statement.Op == token.AND {
				if object := directObject(info, statement.X); object != nil {
					counts[object] += 2
				}
			}
			return true
		case *ast.AssignStmt:
			targets, rights = statement.Lhs, statement.Rhs
		case *ast.ValueSpec:
			if len(statement.Values) == 0 {
				return true
			}
			for _, name := range statement.Names {
				targets = append(targets, name)
			}
			rights = statement.Values
		default:
			return true
		}
		for index, target := range targets {
			object := directObject(info, target)
			if object == nil {
				continue
			}
			counts[object]++
			if nested {
				counts[object]++
			}
			if index == 0 && len(rights) == 1 {
				values[object] = rights[0]
			} else if len(rights) == len(targets) {
				values[object] = rights[index]
			} else {
				values[object] = nil
			}
		}
		return true
	}
	ast.Inspect(body, inspect)
	result := make(map[types.Object]ast.Expr)
	for object, value := range values {
		if counts[object] == 1 && value != nil {
			result[object] = value
		}
	}
	return result
}

// decompressorConstructor returns the compression format a call constructs
// a decompressing reader for, and the compressed source it reads when the
// call takes one.
func decompressorConstructor(info *types.Info, call *ast.CallExpr) (string, ast.Expr) {
	callee := staticCalleeFunc(info, call)
	if callee == nil || callee.Pkg() == nil {
		return "", nil
	}
	signature, _ := callee.Type().(*types.Signature)
	if signature == nil {
		return "", nil
	}
	if signature.Recv() != nil {
		if callee.Pkg().Path() == "archive/zip" &&
			callee.Name() == "Open" &&
			(namedReceiver(signature.Recv().Type(), "archive/zip", "File") ||
				namedReceiver(signature.Recv().Type(), "archive/zip", "Reader")) {
			return "zip", nil
		}
		return "", nil
	}
	var source ast.Expr
	if len(call.Args) > 0 {
		source = call.Args[0]
	}
	switch callee.Pkg().Path() {
	case "compress/gzip", "compress/bzip2", "compress/lzw":
		if callee.Name() == "NewReader" {
			return callee.Pkg().Name(), source
		}
	case "compress/zlib", "compress/flate":
		if callee.Name() == "NewReader" || callee.Name() == "NewReaderDict" {
			return callee.Pkg().Name(), source
		}
	}
	return "", nil
}

// embeddedFieldPath returns the embedded field names a field selection
// passes through, such as ".Request" for c.Body promoted from an embedded
// *http.Request, so both spellings of a field get the same key.
func embeddedFieldPath(selection *types.Selection) string {
	index := selection.Index()
	path := ""
	type_ := selection.Recv()
	for _, position := range index[:len(index) - 1] {
		structure, _ := structUnder(type_)
		if structure == nil || position >= structure.NumFields() {
			return path
		}
		field := structure.Field(position)
		path += "." + field.Name()
		type_ = field.Type()
	}
	return path
}

// fieldOwner returns the type whose struct declares the selected field,
// following any embedded fields the selection passes through.
func fieldOwner(selection *types.Selection) types.Type {
	index := selection.Index()
	type_ := selection.Recv()
	for _, position := range index[:len(index) - 1] {
		structure, _ := structUnder(type_)
		if structure == nil || position >= structure.NumFields() {
			return type_
		}
		type_ = structure.Field(position).Type()
	}
	return type_
}

func structUnder(type_ types.Type) (*types.Struct, bool) {
	type_ = types.Unalias(type_)
	if pointer, ok := type_.(*types.Pointer); ok {
		type_ = types.Unalias(pointer.Elem())
	}
	structure, ok := type_.Underlying().(*types.Struct)
	return structure, ok
}
