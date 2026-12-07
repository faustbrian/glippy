package rules

import (
	"fmt"
	"go/ast"
	"go/types"

	"golang.org/x/tools/go/types/typeutil"
)

// requestTaintSink names a call argument that must not carry request input,
// and how to describe the finding.
type requestTaintSink struct {
	ruleID string
	message string
	help string
	arguments func(info *types.Info, call *ast.CallExpr) []ast.Expr
}

// runRequestTaintSink reports, in one function declaration, the sink
// arguments that carry request input, using the shared untrusted input
// tracking without sanitizers.
func runRequestTaintSink(
	ctx *TypesContext,
	node ast.Node,
	sink requestTaintSink,
) ([]Finding, error) {
	declaration, ok := node.(*ast.FuncDecl)
	if !ok || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"%s requires a function declaration and type information",
			sink.ruleID,
		)
	}
	if declaration.Body == nil || isTestSourceFile(ctx) {
		return nil, nil
	}
	info := ctx.Info()
	if !hasUntrustedSources(info, declaration.Type.Params, declaration.Body) {
		return nil, nil
	}
	input := newUntrustedInput(info, declaration.Type.Params, declaration.Body, taintPolicy{})
	var tainted []ast.Expr
	ast.Inspect(
		declaration.Body,
		func(node ast.Node) bool {
			call, ok := node.(*ast.CallExpr)
			if !ok {
				return true
			}
			for _, argument := range sink.arguments(info, call) {
				if input.kind(argument) & (taintRequest | taintRequestPath) != 0 {
					tainted = append(tainted, argument)
				}
			}
			return true
		},
	)
	findings := make([]Finding, 0, len(tainted))
	for _, argument := range tainted {
		range_, err := ctx.Range(argument)
		if err != nil {
			return nil, err
		}
		findings = append(
			findings,
			Finding{
				MessageKey: sink.ruleID,
				Message: sink.message,
				Range: range_,
				Help: sink.help,
			},
		)
	}
	return findings, nil
}

// requestTaintLimitations are the tracking limits every request taint rule
// shares with path-traversal.
var requestTaintLimitations = []string{
	"Request input is read only from the *http.Request parameters of the function or of function literals inside it; a request passed through a struct, a helper, or a context value is not followed, nor are router parameters.",
	"Values are followed through assignments, concatenation, conversions, selectors, methods called on them, and the string functions of fmt, strings, path, path/filepath, and net/url, within one function declaration; values stored in struct fields or returned from other functions are not. Numeric and boolean values carry no taint.",
	"No check removes the taint: an allow list or validation before the call is not recognized, so such a call needs a suppression with the reason.",
	"Test files and function literals outside a function declaration are not reported.",
	"Generated files and packages with type errors are excluded.",
}

// calledFunction returns the function call invokes, or nil.
func calledFunction(info *types.Info, call *ast.CallExpr) *types.Func {
	function, _ := typeutil.Callee(info, call).(*types.Func)
	if function == nil || function.Pkg() == nil {
		return nil
	}
	return function
}

// commandArguments returns the program and arguments of exec.Command and
// exec.CommandContext.
func commandArguments(info *types.Info, call *ast.CallExpr) []ast.Expr {
	function := calledFunction(info, call)
	if function == nil || function.Pkg().Path() != "os/exec" {
		return nil
	}
	switch function.Name() {
	case "Command":
		return call.Args
	case "CommandContext":
		// The call type-checked, so it has the context argument.
		return call.Args[1:]
	}
	return nil
}

type commandInjectionRule struct{}

// NewCommandInjectionRule constructs the restriction rule for commands built
// from request input.
func NewCommandInjectionRule() Rule {
	return commandInjectionRule{}
}

func (commandInjectionRule) Metadata() Metadata {
	metadata := securityMetadata(
		"command-injection",
		"detects commands whose program or arguments come from request input",
		"A program name, a shell script, or an argument taken from an HTTP request lets the client choose what runs: \"sh -c\" with request text runs arbitrary shell, a request-chosen program runs anything on the PATH, and even a plain argument can be an option such as --output=/etc/passwd. This restriction rule reports a program or argument of exec.Command or exec.CommandContext that carries request input, as gosec does with G702. Map the request to a fixed command from an allow list, and pass data after a -- separator.",
		[]NodeKind{NodeFuncDecl},
		requestTaintLimitations,
		Example{
			Title: "Choose the command from an allow list",
			Incorrect: "cmd := exec.Command(\"sh\", \"-c\", r.FormValue(\"script\"))",
			Correct: "cmd := exec.Command(\"convert\", \"--\", localPath)",
		},
	)
	metadata.Presets = []Preset{PresetRestriction}
	return metadata
}

func (commandInjectionRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	return runRequestTaintSink(
		ctx,
		node,
		requestTaintSink{
			ruleID: "command-injection",
			message: "the command is built from request input, so the client can choose what runs",
			help: "map the request to a fixed command from an allow list, and pass data after a -- separator",
			arguments: commandArguments,
		},
	)
}

// requestURLArguments returns the URL argument of the net/http calls that
// send a request or build one: the package functions Get, Head, Post,
// PostForm, NewRequest, and NewRequestWithContext, and the Client methods
// Get, Head, Post, and PostForm.
func requestURLArguments(info *types.Info, call *ast.CallExpr) []ast.Expr {
	function := calledFunction(info, call)
	if function == nil || function.Pkg().Path() != "net/http" {
		return nil
	}
	index := -1
	switch function.Name() {
	case "Get", "Head", "Post", "PostForm":
		index = 0
	case "NewRequest":
		index = 1
	case "NewRequestWithContext":
		index = 2
	}
	if index < 0 || index >= len(call.Args) {
		return nil
	}
	signature := function.Type().(*types.Signature)
	if signature.Recv() != nil &&
		!isNamedReceiver(signature.Recv().Type(), "net/http", "Client") {
		return nil
	}
	return []ast.Expr{call.Args[index]}
}

type requestForgeryRule struct{}

// NewRequestForgeryRule constructs the restriction rule for outgoing HTTP
// requests whose URL comes from request input.
func NewRequestForgeryRule() Rule {
	return requestForgeryRule{}
}

func (requestForgeryRule) Metadata() Metadata {
	metadata := securityMetadata(
		"request-forgery",
		"detects outgoing HTTP requests whose URL comes from request input",
		"A server that fetches a URL taken from a request lets the client make it call any host the server can reach: cloud metadata endpoints such as 169.254.169.254, internal services, and loopback ports behind the firewall. This is server-side request forgery. This restriction rule reports the URL argument of http.Get, Head, Post, PostForm, NewRequest, NewRequestWithContext, and the matching http.Client methods when it carries request input, as gosec does with G704 and, for its variable-URL form, G107. Map the request to a URL from an allow list, or parse the URL and check its scheme and host against one before the call.",
		[]NodeKind{NodeFuncDecl},
		requestTaintLimitations,
		Example{
			Title: "Fetch only allow-listed hosts",
			Incorrect: "resp, err := http.Get(r.URL.Query().Get(\"url\"))",
			Correct: "target, ok := allowedFeeds[r.URL.Query().Get(\"feed\")]\nif !ok {\n\treturn errUnknownFeed\n}\nresp, err := client.Get(target)",
		},
	)
	metadata.Presets = []Preset{PresetRestriction}
	return metadata
}

func (requestForgeryRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	return runRequestTaintSink(
		ctx,
		node,
		requestTaintSink{
			ruleID: "request-forgery",
			message: "the outgoing request's URL comes from request input, so the client chooses which host the server calls",
			help: "map the request to a URL from an allow list, or check the parsed URL's scheme and host against one",
			arguments: requestURLArguments,
		},
	)
}
