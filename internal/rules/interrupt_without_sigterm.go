package rules

import (
	"fmt"
	"go/ast"
	"go/types"
	"path/filepath"
	"strings"
)

type interruptWithoutSIGTERMRule struct {
	server bool
}

// NewServerIgnoresSIGTERMRule constructs the rule for a package that starts
// a server and stops on an interrupt but not on SIGTERM.
func NewServerIgnoresSIGTERMRule() Rule {
	return interruptWithoutSIGTERMRule{server: true}
}

// NewInterruptWithoutSIGTERMRule constructs the opt-in rule for any other
// package that stops on an interrupt but not on SIGTERM.
func NewInterruptWithoutSIGTERMRule() Rule {
	return interruptWithoutSIGTERMRule{server: false}
}

const sigtermDocumentation = "Kubernetes, Docker, systemd and most process managers stop a process with SIGTERM and kill it after a grace period. A program that asks signal.Notify or signal.NotifyContext for os.Interrupt or syscall.SIGINT, but not syscall.SIGTERM, runs its graceful shutdown on Ctrl-C locally and never on a deploy: SIGTERM keeps its default action and ends the process at once, with requests and messages still in flight. Add syscall.SIGTERM to the signal list."

func (rule interruptWithoutSIGTERMRule) Metadata() Metadata {
	limitations := []string{
		"Only calls whose signals are all written as os.Interrupt, os.Kill, or syscall or golang.org/x/sys/unix signal constants are checked; a signal list passed as a variable or spread with ... is not.",
		"A package that asks for SIGTERM in any other signal.Notify or signal.NotifyContext call is not reported, since that call may run the shutdown.",
		"Test files are not checked.",
	}
	if rule.server {
		return Metadata{
			ID: "server-ignores-sigterm",
			Summary: "detects servers that handle an interrupt but not SIGTERM, so their graceful shutdown never runs on a deploy",
			Documentation: sigtermDocumentation +
				" The rule reports such a call in a package that starts an HTTP or gRPC server: net/http's ListenAndServe, ListenAndServeTLS, Serve or ServeTLS, as a function or an http.Server method, or a grpc.Server's Serve. interrupt-without-sigterm reports the same call in other packages.",
			DefaultSeverity: SeverityWarn,
			Presets: []Preset{PresetSuspicious},
			MinimumGoVersion: "1.25",
			Requirement: RequireTypes,
			NodeInterests: []NodeKind{NodeCallExpr},
			Categories: []Category{CategoryCorrectness, CategorySuspicious},
			KnownLimitations: append(
				[]string{
					"A server is recognized only by a call in the same package; a server started in another package, such as a bootstrap or platform library, makes the call an interrupt-without-sigterm report instead.",
				},
				limitations...,
			),
			Examples: sigtermExamples(),
		}
	}
	return Metadata{
		ID: "interrupt-without-sigterm",
		Summary: "detects signal handling for an interrupt without SIGTERM",
		Documentation: sigtermDocumentation +
			" The rule reports such a call in a package that starts no HTTP or gRPC server itself, which server-ignores-sigterm covers. A command-line tool that only needs to stop on Ctrl-C is correct without SIGTERM, so the rule is opt-in, for codebases whose processes run under a process manager.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeCallExpr},
		Categories: []Category{CategoryCorrectness, CategorySuspicious},
		KnownLimitations: limitations,
		Examples: sigtermExamples(),
	}
}

func sigtermExamples() []Example {
	return []Example{
		{
			Title: "Stop on SIGTERM too",
			Incorrect: "ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)\ndefer stop()",
			Correct: "ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)\ndefer stop()",
		},
	}
}

func (rule interruptWithoutSIGTERMRule) RunTypes(
	ctx *TypesContext,
	node ast.Node,
) ([]Finding, error) {
	call, ok := node.(*ast.CallExpr)
	if !ok || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"%s requires a call expression and type information",
			rule.Metadata().ID,
		)
	}
	if ctx.File() != nil && strings.HasSuffix(filepath.Base(ctx.File().Path()), "_test.go") {
		return nil, nil
	}
	signals, ok := notifySignals(ctx.Info(), call)
	if !ok || !signals.interrupt || signals.terminate {
		return nil, nil
	}
	state := sigtermStateFor(ctx)
	if state.terminate || state.server != rule.server {
		return nil, nil
	}
	range_, err := ctx.Range(call)
	if err != nil {
		return nil, err
	}
	message := "this signal handling stops on an interrupt but not on SIGTERM, which process managers send to stop a process"
	if rule.server {
		message = "this server stops on an interrupt but not on SIGTERM, so its graceful shutdown never runs when a deploy stops it"
	}
	return []Finding{
		{
			MessageKey: rule.Metadata().ID,
			Message: message,
			Range: range_,
			Help: "add syscall.SIGTERM to the signal list",
		},
	}, nil
}

// notifiedSignals records which stop signals a call asks for.
type notifiedSignals struct {
	interrupt bool
	terminate bool
}

// notifySignals returns the signals a signal.Notify or signal.NotifyContext
// call asks for, and false when the call is neither or a signal is not a
// known constant or variable. A call with no signals asks for all of them.
func notifySignals(info *types.Info, call *ast.CallExpr) (notifiedSignals, bool) {
	function := directStandardFunction(info, call.Fun, "os/signal")
	if function == nil ||
		function.Name() != "Notify" && function.Name() != "NotifyContext" ||
		call.Ellipsis.IsValid() ||
		len(call.Args) < 1 {
		return notifiedSignals{}, false
	}
	arguments := call.Args[1:]
	if len(arguments) == 0 {
		return notifiedSignals{interrupt: true, terminate: true}, true
	}
	var result notifiedSignals
	for _, argument := range arguments {
		var identifier *ast.Ident
		switch value := ast.Unparen(argument).(type) {
		case *ast.Ident:
			identifier = value
		case *ast.SelectorExpr:
			identifier = value.Sel
		default:
			return notifiedSignals{}, false
		}
		object := info.Uses[identifier]
		if object == nil || object.Pkg() == nil {
			return notifiedSignals{}, false
		}
		name := object.Pkg().Path() + "." + object.Name()
		switch name {
		case "os.Interrupt", "syscall.SIGINT", "golang.org/x/sys/unix.SIGINT":
			result.interrupt = true
		case "syscall.SIGTERM", "golang.org/x/sys/unix.SIGTERM":
			result.terminate = true
		default:
			if _, constant := object.(*types.Const); !constant && name != "os.Kill" {
				return notifiedSignals{}, false
			}
		}
	}
	return result, true
}

// sigtermPackageState records what the package's production files do.
type sigtermPackageState struct {
	// server records that the package starts an HTTP or gRPC server.
	server bool
	// terminate records that some call asks for SIGTERM.
	terminate bool
}

func sigtermStateFor(ctx *TypesContext) sigtermPackageState {
	build := func() any {
		files := make([]*ast.File, 0)
		syntax := ctx.PackageSyntax()
		for index := range syntax.Len() {
			files = append(files, syntax.At(index))
		}
		if len(files) == 0 {
			files = append(files, ctx.Syntax())
		}
		var state sigtermPackageState
		for _, file := range files {
			if file == nil ||
				strings.HasSuffix(
					ctx.fileSet.Position(file.Pos()).Filename,
					"_test.go",
				) {
				continue
			}
			ast.Inspect(
				file,
				func(node ast.Node) bool {
					call, ok := node.(*ast.CallExpr)
					if !ok {
						return true
					}
					if signals, ok := notifySignals(ctx.Info(), call);
						ok && signals.terminate {
						state.terminate = true
					}
					if startsServer(ctx.Info(), call) {
						state.server = true
					}
					return true
				},
			)
		}
		return state
	}
	if ctx.PackageSyntax() != nil {
		return ctx.PackageSyntax().memoized(
			"sigterm-package-state",
			build,
		).(sigtermPackageState)
	}
	return ctx.memoized("sigterm-package-state", build).(sigtermPackageState)
}

// startsServer reports whether a call starts an HTTP or gRPC server.
func startsServer(info *types.Info, call *ast.CallExpr) bool {
	selector, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	if !ok {
		return false
	}
	function, ok := info.Uses[selector.Sel].(*types.Func)
	if !ok || function.Pkg() == nil {
		return false
	}
	path := function.Pkg().Path()
	name := function.Name()
	receiver := function.Signature().Recv()
	switch {
	case path == "net/http":
		switch name {
		case "ListenAndServe", "ListenAndServeTLS", "Serve", "ServeTLS":
		default:
			return false
		}
		return receiver == nil || sigtermReceiverNamed(receiver.Type(), "Server")
	case path == "google.golang.org/grpc":
		return name == "Serve" &&
			receiver != nil &&
			sigtermReceiverNamed(receiver.Type(), "Server")
	}
	return false
}

func sigtermReceiverNamed(type_ types.Type, name string) bool {
	if pointer, ok := type_.(*types.Pointer); ok {
		type_ = pointer.Elem()
	}
	named, ok := types.Unalias(type_).(*types.Named)
	return ok && named.Obj().Name() == name
}
