package rules

import (
	"fmt"
	"go/ast"
	"go/types"
	htmltemplate "html/template"
	"net"
	"net/url"
	"strconv"
	"strings"
	texttemplate "text/template"
	"time"
)

type invalidTemplateRule struct{}

type invalidTimeParseLayoutRule struct{}

type execCommandShellStringRule struct{}

type invalidURLRule struct{}

type swappedSeekArgumentsRule struct{}

type invalidListenAddressRule struct{}

const swapSeekArgumentsFix = "swap-seek-arguments"

// NewInvalidTemplateRule constructs the rule for constant templates that fail
// to parse.
func NewInvalidTemplateRule() Rule {
	return invalidTemplateRule{}
}

// NewInvalidTimeParseLayoutRule constructs the rule for constant time.Parse
// layouts that are not built from Go's reference time.
func NewInvalidTimeParseLayoutRule() Rule {
	return invalidTimeParseLayoutRule{}
}

// NewExecCommandShellStringRule constructs the rule for exec.Command program
// names that look like a whole shell command.
func NewExecCommandShellStringRule() Rule {
	return execCommandShellStringRule{}
}

// NewInvalidURLRule constructs the rule for constant URLs that url.Parse
// rejects.
func NewInvalidURLRule() Rule {
	return invalidURLRule{}
}

// NewSwappedSeekArgumentsRule constructs the rule for Seek calls that pass a
// whence constant as the offset.
func NewSwappedSeekArgumentsRule() Rule {
	return swappedSeekArgumentsRule{}
}

// NewInvalidListenAddressRule constructs the rule for constant listen
// addresses without a valid port.
func NewInvalidListenAddressRule() Rule {
	return invalidListenAddressRule{}
}

func constantArgumentMetadata(
	id string,
	summary string,
	documentation string,
	limitations []string,
	example Example,
) Metadata {
	return Metadata{
		ID: id,
		Summary: summary,
		Documentation: documentation,
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeCallExpr},
		Categories: []Category{CategoryCorrectness, CategorySuspicious},
		KnownLimitations: limitations,
		Examples: []Example{example},
	}
}

func (invalidTemplateRule) Metadata() Metadata {
	return constantArgumentMetadata(
		"invalid-template",
		"detects constant templates with syntax errors",
		"A template parsed from a constant string with a syntax error, such as an unclosed action, fails at run time every time. Staticcheck reports the same mistake as SA1001.",
		[]string{
			"Only Parse called directly on the result of text/template.New or html/template.New is checked, because a template built another way may set different delimiters or functions.",
			"Only syntax errors are reported; a call to a function the template does not define yet is not, because Funcs may add it later.",
		},
		Example{
			Title: "Close every template action",
			Incorrect: "template.New(\"name\").Parse(\"{{.Name}\")",
			Correct: "template.New(\"name\").Parse(\"{{.Name}}\")",
		},
	)
}

func (invalidTemplateRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	call, err := constantArgumentCall(ctx, node, "invalid-template")
	if err != nil {
		return nil, err
	}
	selector, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	if !ok || len(call.Args) != 1 {
		return nil, nil
	}
	method := methodObject(ctx.Info(), selector)
	if method == nil || method.Name() != "Parse" {
		return nil, nil
	}
	kind := templatePackage(method)
	receiver, ok := ast.Unparen(selector.X).(*ast.CallExpr)
	if kind == "" || !ok {
		return nil, nil
	}
	constructor := directStandardFunction(ctx.Info(), receiver.Fun, kind)
	text, ok := constantString(ctx.Info(), call.Args[0])
	if constructor == nil || constructor.Name() != "New" || !ok {
		return nil, nil
	}
	if kind == "text/template" {
		_, err = texttemplate.New("").Parse(text)
	} else {
		_, err = htmltemplate.New("").Parse(text)
	}
	if err == nil ||
		!strings.Contains(err.Error(), "unexpected") &&
			!strings.Contains(err.Error(), "bad character") {
		return nil, nil
	}
	return constantArgumentFinding(
		ctx,
		call.Args[0],
		"invalid-template",
		err.Error(),
		"fix the template syntax",
	)
}

func templatePackage(method *types.Func) string {
	signature := method.Type().(*types.Signature)
	pointer, ok := signature.Recv().Type().(*types.Pointer)
	if !ok {
		return ""
	}
	named, ok := pointer.Elem().(*types.Named)
	if !ok || named.Obj().Name() != "Template" {
		return ""
	}
	switch path := named.Obj().Pkg().Path(); path {
	case "text/template", "html/template":
		return path
	}
	return ""
}

func (invalidTimeParseLayoutRule) Metadata() Metadata {
	return constantArgumentMetadata(
		"invalid-time-parse-layout",
		"detects constant time.Parse layouts that do not describe Go's reference time",
		"time.Parse needs a layout written in Go's reference time, Mon Jan 2 15:04:05 MST 2006. A constant layout that cannot parse itself, such as \"2006-01-02 13:04\" with 13 where the 24-hour token 15 belongs, makes every call fail. Staticcheck reports the same mistake as SA1002; time-layout covers only the transposed 2006-02-01 date.",
		[]string{
			"Only constant layouts passed directly to time.Parse are checked; a layout held in a local variable or a call through a function value, time.ParseInLocation, and Format are not, while Staticcheck follows both.",
			"A layout is valid when time.Parse accepts it as its own input, after underscores become spaces and Z becomes a minus sign, as in Staticcheck. A layout without any reference element, such as \"YYYY-MM-DD\", matches itself literally and is not reported.",
		},
		Example{
			Title: "Write the layout in the reference time",
			Incorrect: "time.Parse(\"2006-01-02 13:04\", value)",
			Correct: "time.Parse(\"2006-01-02 15:04\", value)",
		},
	)
}

func (invalidTimeParseLayoutRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	call, err := constantArgumentCall(ctx, node, "invalid-time-parse-layout")
	if err != nil {
		return nil, err
	}
	function := directStandardFunction(ctx.Info(), call.Fun, "time")
	if function == nil || function.Name() != "Parse" || len(call.Args) != 2 {
		return nil, nil
	}
	layout, ok := constantString(ctx.Info(), call.Args[0])
	if !ok {
		return nil, nil
	}
	layout = strings.ReplaceAll(layout, "_", " ")
	layout = strings.ReplaceAll(layout, "Z", "-")
	if _, err := time.Parse(layout, layout); err != nil {
		return constantArgumentFinding(
			ctx,
			call.Args[0],
			"invalid-time-parse-layout",
			err.Error(),
			"write the layout in Go's reference time, Mon Jan 2 15:04:05 MST 2006",
		)
	}
	return nil, nil
}

func (execCommandShellStringRule) Metadata() Metadata {
	return constantArgumentMetadata(
		"exec-command-shell-string",
		"detects exec.Command program names that contain a whole command line",
		"exec.Command runs the program named by its first argument and passes the rest as arguments without a shell. A constant first argument such as \"ls -la\" names a program called \"ls -la\", which does not exist. Staticcheck reports the same mistake as SA1005.",
		[]string{
			"Only constant program names passed to exec.Command and exec.CommandContext are checked.",
			"A name containing a slash or a backslash is treated as a path, which may contain spaces, and is not reported.",
		},
		Example{
			Title: "Pass arguments separately",
			Incorrect: "exec.Command(\"git status\")",
			Correct: "exec.Command(\"git\", \"status\")",
		},
	)
}

func (execCommandShellStringRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	call, err := constantArgumentCall(ctx, node, "exec-command-shell-string")
	if err != nil {
		return nil, err
	}
	function := directStandardFunction(ctx.Info(), call.Fun, "os/exec")
	index := -1
	if function != nil && function.Name() == "Command" {
		index = 0
	}
	if function != nil && function.Name() == "CommandContext" {
		index = 1
	}
	if index < 0 || len(call.Args) <= index {
		return nil, nil
	}
	name, ok := constantString(ctx.Info(), call.Args[index])
	if !ok || !strings.Contains(name, " ") || strings.ContainsAny(name, `\/`) {
		return nil, nil
	}
	return constantArgumentFinding(
		ctx,
		call.Args[index],
		"exec-command-shell-string",
		"exec." +
			function.Name() +
			" program name looks like a shell command, but a program name or path is expected",
		"pass the program name alone and each argument separately",
	)
}

func (invalidURLRule) Metadata() Metadata {
	return constantArgumentMetadata(
		"invalid-url",
		"detects constant URLs that url.Parse rejects",
		"url.Parse returns an error for a constant string that is not a valid URL, such as \":\" or one with a control character, so every call fails. Staticcheck reports the same mistake as SA1007.",
		[]string{
			"Only constant strings passed directly to url.Parse are checked; a string held in a local variable, a call through a function value, and url.ParseRequestURI are not, while Staticcheck follows both.",
		},
		Example{
			Title: "Give the URL a scheme before the colon",
			Incorrect: "url.Parse(\"://example.com\")",
			Correct: "url.Parse(\"https://example.com\")",
		},
	)
}

func (invalidURLRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	call, err := constantArgumentCall(ctx, node, "invalid-url")
	if err != nil {
		return nil, err
	}
	function := directStandardFunction(ctx.Info(), call.Fun, "net/url")
	if function == nil || function.Name() != "Parse" || len(call.Args) != 1 {
		return nil, nil
	}
	text, ok := constantString(ctx.Info(), call.Args[0])
	if !ok {
		return nil, nil
	}
	if _, err := url.Parse(text); err != nil {
		return constantArgumentFinding(
			ctx,
			call.Args[0],
			"invalid-url",
			fmt.Sprintf("%q is not a valid URL: %s", text, err),
			"fix the URL",
		)
	}
	return nil, nil
}

func (swappedSeekArgumentsRule) Metadata() Metadata {
	metadata := constantArgumentMetadata(
		"swapped-seek-arguments",
		"detects Seek calls that pass a whence constant as the offset",
		"io.Seeker's Seek takes the offset first and the whence value second. Passing io.SeekStart, io.SeekCurrent, or io.SeekEnd first seeks to a small offset from the wrong position. Staticcheck reports the same mistake as SA1013.",
		[]string{
			"Only a first argument written as io.SeekStart, io.SeekCurrent, or io.SeekEnd is reported; a literal 0, 1, or 2 or a local constant is not.",
			"The method must be named Seek and have io.Seeker's signature.",
		},
		Example{
			Title: "Pass the offset first",
			Incorrect: "file.Seek(io.SeekStart, 0)",
			Correct: "file.Seek(0, io.SeekStart)",
		},
	)
	metadata.Fixes = []FixMetadata{
		{
			Name: swapSeekArgumentsFix,
			Description: "swap the offset and whence arguments",
			Safety: FixSuggestion,
		},
	}
	return metadata
}

func (swappedSeekArgumentsRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	call, err := constantArgumentCall(ctx, node, "swapped-seek-arguments")
	if err != nil {
		return nil, err
	}
	selector, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	if !ok || len(call.Args) != 2 {
		return nil, nil
	}
	method := methodObject(ctx.Info(), selector)
	whence := ioWhenceConstant(ctx.Info(), call.Args[0])
	if method == nil || method.Name() != "Seek" || whence == nil || !seekerSignature(method) {
		return nil, nil
	}
	callRange, err := ctx.Range(call)
	if err != nil {
		return nil, err
	}
	firstRange, err := ctx.Range(call.Args[0])
	if err != nil {
		return nil, err
	}
	secondRange, err := ctx.Range(call.Args[1])
	if err != nil {
		return nil, err
	}
	content := ctx.File().Bytes()
	first := string(content[firstRange.Start:firstRange.End])
	second := string(content[secondRange.Start:secondRange.End])
	return []Finding{
		{
			MessageKey: "swapped-seek-arguments",
			Message: "the first argument of Seek is the offset, but io." +
				whence.Name() +
				" is passed instead",
			Range: callRange,
			Help: "pass the offset first and the whence value second",
			Fixes: []Fix{
				{
					Name: swapSeekArgumentsFix,
					Safety: FixSuggestion,
					Edits: []Edit{
						{Range: firstRange, NewText: second},
						{Range: secondRange, NewText: first},
					},
				},
			},
		},
	}, nil
}

// ioWhenceConstant returns io.SeekStart, io.SeekCurrent, or io.SeekEnd when
// the expression names one of them through a package selector.
func ioWhenceConstant(info *types.Info, expression ast.Expr) *types.Const {
	selector, ok := ast.Unparen(expression).(*ast.SelectorExpr)
	if !ok {
		return nil
	}
	whence, ok := info.Uses[selector.Sel].(*types.Const)
	if !ok ||
		whence.Pkg() == nil ||
		whence.Pkg().Path() != "io" ||
		whence.Name() != "SeekStart" &&
			whence.Name() != "SeekCurrent" &&
			whence.Name() != "SeekEnd" {
		return nil
	}
	return whence
}

// seekerSignature reports whether the method has io.Seeker's signature,
// func(offset int64, whence int) (int64, error).
func seekerSignature(method *types.Func) bool {
	signature := method.Type().(*types.Signature)
	parameters := signature.Params()
	results := signature.Results()
	return !signature.Variadic() &&
		parameters.Len() == 2 &&
		results.Len() == 2 &&
		types.Identical(parameters.At(0).Type(), types.Typ[types.Int64]) &&
		types.Identical(parameters.At(1).Type(), types.Typ[types.Int]) &&
		types.Identical(results.At(0).Type(), types.Typ[types.Int64]) &&
		types.Identical(results.At(1).Type(), types.Universe.Lookup("error").Type())
}

func (invalidListenAddressRule) Metadata() Metadata {
	return constantArgumentMetadata(
		"invalid-listen-address",
		"detects constant listen addresses without a valid port or service name",
		"http.ListenAndServe and ListenAndServeTLS need a host:port address. A constant such as \"localhost\" or \"localhost:8080/\" has no valid port, so the server fails to start. Staticcheck reports the same mistake as SA1020.",
		[]string{
			"Only constant addresses passed directly to net/http.ListenAndServe and ListenAndServeTLS are checked; an address held in a local variable or a call through a function value is not, while Staticcheck follows both.",
			"An empty address is valid and means :http, and an empty port such as \":\" is valid and picks a free port. The host part is not validated.",
		},
		Example{
			Title: "Include the port",
			Incorrect: "http.ListenAndServe(\"localhost\", handler)",
			Correct: "http.ListenAndServe(\"localhost:8080\", handler)",
		},
	)
}

func (invalidListenAddressRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	call, err := constantArgumentCall(ctx, node, "invalid-listen-address")
	if err != nil {
		return nil, err
	}
	function := directStandardFunction(ctx.Info(), call.Fun, "net/http")
	if function == nil ||
		function.Name() != "ListenAndServe" && function.Name() != "ListenAndServeTLS" ||
		len(call.Args) == 0 {
		return nil, nil
	}
	address, ok := constantString(ctx.Info(), call.Args[0])
	if !ok || validListenAddress(address) {
		return nil, nil
	}
	return constantArgumentFinding(
		ctx,
		call.Args[0],
		"invalid-listen-address",
		"invalid port or service name in host:port pair",
		"write the address as host:port, such as localhost:8080 or :http",
	)
}

func validListenAddress(address string) bool {
	if address == "" {
		return true
	}
	_, port, err := net.SplitHostPort(address)
	if err != nil {
		return false
	}
	if port == "" {
		return true
	}
	if number, err := strconv.ParseInt(port, 10, 64); err == nil {
		return number >= 0 && number <= 65535
	}
	return validServiceName(port)
}

func validServiceName(name string) bool {
	if len(name) < 1 ||
		len(name) > 15 ||
		name[0] == '-' ||
		name[len(name) - 1] == '-' ||
		strings.Contains(name, "--") {
		return false
	}
	letter := false
	for _, character := range name {
		switch {
		case character >= 'A' && character <= 'Z', character >= 'a' && character <= 'z':
			letter = true
		case character >= '0' && character <= '9', character == '-':
		default:
			return false
		}
	}
	return letter
}

func constantArgumentCall(ctx *TypesContext, node ast.Node, rule string) (*ast.CallExpr, error) {
	call, ok := node.(*ast.CallExpr)
	if !ok || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf("%s requires a call expression and type information", rule)
	}
	return call, nil
}

func methodObject(info *types.Info, selector *ast.SelectorExpr) *types.Func {
	selection := info.Selections[selector]
	if selection == nil || selection.Kind() != types.MethodVal {
		return nil
	}
	return selection.Obj().(*types.Func)
}

func constantArgumentFinding(
	ctx *TypesContext,
	argument ast.Expr,
	key string,
	message string,
	help string,
) ([]Finding, error) {
	range_, err := ctx.Range(argument)
	if err != nil {
		return nil, err
	}
	return []Finding{{MessageKey: key, Message: message, Range: range_, Help: help}}, nil
}
