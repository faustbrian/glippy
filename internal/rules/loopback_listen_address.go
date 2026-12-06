package rules

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"net"
	"strconv"
	"strings"
)

const loopbackListenAddressID = "loopback-listen-address"

type loopbackListenAddressRule struct{}

// NewLoopbackListenAddressRule constructs the rule for main programs that
// listen on a loopback address.
func NewLoopbackListenAddressRule() Rule {
	return loopbackListenAddressRule{}
}

func (loopbackListenAddressRule) Metadata() Metadata {
	return Metadata{
		ID: loopbackListenAddressID,
		Summary: "detects main programs that listen on a constant loopback address",
		Documentation: "A server that listens on localhost, 127.0.0.1 or ::1 accepts connections only from inside its own network namespace. In a container that is the container itself, so the port mapping, the service and every other pod see a closed port, although the program works on a developer machine. The rule reports a constant address with a loopback host and a port other than 0 passed to net.Listen, net.ListenPacket, http.ListenAndServe or http.ListenAndServeTLS, or set as the Addr of an http.Server, in a main package.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeCallExpr, NodeCompositeLit, NodeAssignStmt},
		Categories: []Category{CategoryCorrectness},
		KnownLimitations: []string{
			"Only constant addresses are read, including named constants; an address from configuration, an environment variable or a struct tag default is not followed.",
			"A loopback host is localhost, an address in 127.0.0.0/8, or ::1. An empty port or port 0, such as 00, asks for an ephemeral port, which test servers and probes use, and is not reported.",
			"Programs that bind loopback on purpose, such as an admin port behind a sidecar, a local proxy or a developer tool, are reported; they are why this is a restriction rule.",
			"Only main packages are checked, and test files, generated files and packages with type errors are excluded.",
		},
		Examples: []Example{
			{
				Title: "Listen on every interface",
				Incorrect: "log.Fatal(http.ListenAndServe(\"127.0.0.1:8080\", handler))",
				Correct: "log.Fatal(http.ListenAndServe(config.ListenAddress, handler))",
			},
		},
	}
}

func (loopbackListenAddressRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	if ctx == nil || ctx.Info() == nil || ctx.Package() == nil {
		return nil, fmt.Errorf("%s requires type information", loopbackListenAddressID)
	}
	if ctx.Package().Name() != "main" || strings.HasSuffix(ctx.File().Path(), "_test.go") {
		return nil, nil
	}
	address := listenAddressExpression(ctx.Info(), node)
	if address == nil {
		return nil, nil
	}
	value := ctx.Info().Types[address].Value
	if value == nil || value.Kind() != constant.String {
		return nil, nil
	}
	text := constant.StringVal(value)
	if !loopbackListenHost(text) {
		return nil, nil
	}
	range_, err := ctx.Range(address)
	if err != nil {
		return nil, err
	}
	return []Finding{
		{
			MessageKey: loopbackListenAddressID,
			Message: fmt.Sprintf(
				"the program listens on %s, which is unreachable from outside its container",
				text,
			),
			Range: range_,
			Help: "take the address from configuration, or suppress with a reason when loopback is intended",
		},
	}, nil
}

// listenAddressExpression returns the address argument of a listening call,
// the Addr of an http.Server literal, or the value assigned to an
// http.Server's Addr field.
func listenAddressExpression(info *types.Info, node ast.Node) ast.Expr {
	switch node := node.(type) {
	case *ast.CallExpr:
		function := staticCalleeFunc(info, node)
		if function == nil || function.Pkg() == nil || function.Signature().Recv() != nil {
			return nil
		}
		index := -1
		switch function.Pkg().Path() + "." + function.Name() {
		case "net.Listen", "net.ListenPacket":
			index = 1
		case "net/http.ListenAndServe", "net/http.ListenAndServeTLS":
			index = 0
		}
		if index < 0 {
			return nil
		}
		return node.Args[index]
	case *ast.CompositeLit:
		if !httpServer(info.TypeOf(node)) {
			return nil
		}
		for _, element := range node.Elts {
			// http.Server has unexported fields, so a literal outside
			// net/http names every field it sets.
			entry := element.(*ast.KeyValueExpr)
			if entry.Key.(*ast.Ident).Name == "Addr" {
				return entry.Value
			}
		}
	case *ast.AssignStmt:
		if node.Tok != token.ASSIGN || len(node.Lhs) != len(node.Rhs) {
			return nil
		}
		for index, target := range node.Lhs {
			selector, isSelector := ast.Unparen(target).(*ast.SelectorExpr)
			if isSelector &&
				selector.Sel.Name == "Addr" &&
				httpServer(info.TypeOf(selector.X)) {
				return node.Rhs[index]
			}
		}
	}
	return nil
}

func httpServer(type_ types.Type) bool {
	if pointer, isPointer := types.Unalias(type_).(*types.Pointer); isPointer {
		type_ = pointer.Elem()
	}
	named, _ := types.Unalias(type_).(*types.Named)
	return named != nil &&
		named.Obj().Pkg() != nil &&
		named.Obj().Pkg().Path() == netHTTPPackagePath &&
		named.Obj().Name() == "Server"
}

// loopbackListenHost reports a host:port address whose host is loopback and
// whose port is not empty or zero, which ask for an ephemeral port.
func loopbackListenHost(address string) bool {
	host, port, err := net.SplitHostPort(address)
	if err != nil || port == "" {
		return false
	}
	if number, err := strconv.Atoi(port); err == nil && number == 0 {
		return false
	}
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
