package rules

import (
	"fmt"
	"slices"
	"strings"

	"golang.org/x/tools/go/callgraph"
	"golang.org/x/tools/go/ssa"
)

const (
	missingRootCAsID = "missing-root-cas"
	x509RootsFallbackPath = "golang.org/x/crypto/x509roots/fallback"
)

type missingRootCAsRule struct{}

// NewMissingRootCAsRule constructs the rule for programs that verify TLS
// servers without an embedded root certificate bundle.
func NewMissingRootCAsRule() Rule {
	return missingRootCAsRule{}
}

func (missingRootCAsRule) Metadata() Metadata {
	return Metadata{
		ID: missingRootCAsID,
		Summary: "detects main programs that make TLS client connections without embedding root certificates",
		Documentation: "A TLS client verifies the server against the system's root certificates unless its tls.Config names other roots. Images built FROM scratch, and other minimal images without a CA certificates package, have none, so every HTTPS call fails with x509: certificate signed by unknown authority although the program works on a developer machine. Importing golang.org/x/crypto/x509roots/fallback embeds a root bundle that is used when the system has none. The rule builds the whole program, runs rapid type analysis from each main package's init and main functions, and reports a main package whose program reaches a net/http client request or a crypto/tls client dial, when the package does not import golang.org/x/crypto/x509roots/fallback directly or through its dependencies.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		RequiresDependencySyntax: true,
		Categories: []Category{CategoryCorrectness},
		KnownLimitations: []string{
			"An image that ships root certificates, such as distroless/static, an Alpine or Debian image with ca-certificates, or one that sets SSL_CERT_FILE or SSL_CERT_DIR, does not need the embedded bundle; the rule cannot see the image, which is why it is opt-in.",
			"A program that sets tls.Config.RootCAs for every connection, such as a client that only talks to an internal service with a private CA, does not use the system roots and is still reported, as is one that only verifies with InsecureSkipVerify.",
			"A program makes TLS client connections when rapid type analysis from the main package's init and main functions reaches net/http's (*Client).do, which http.Client requests go through, or a net/http RoundTrip method called from outside net/http, such as by httputil.ReverseProxy or through http.DefaultTransport.RoundTrip, even when its only calls use http URLs, because the URL scheme is decided at run time; or when it reaches crypto/tls's Client, Dial, DialWithDialer, QUICClient, (*Dialer).Dial or (*Dialer).DialContext from code outside crypto/tls and net/http. net/http's HTTP/2 transport dials crypto/tls itself in any program that serves HTTP, so a server alone is not reported. As in rapid type analysis generally, a function value that is created but never called counts as reached when the program imports reflect.Value.Call, as any program using fmt does.",
			"The whole program, including the standard library, is loaded from source, and each main package that imports crypto/tls directly or through its dependencies is converted to SSA on its own, which costs seconds per program on a large application.",
			"Packages with type errors anywhere in the program disable the rule for the load.",
		},
		Examples: []Example{
			{
				Title: "Embed the fallback root bundle in the program",
				Incorrect: "package main\n\nimport \"net/http\"\n\nfunc main() {\n\tresponse, err := http.Get(\"https://api.example.com/rates\")\n\t...\n}",
				Correct: "package main\n\nimport (\n\t\"net/http\"\n\n\t_ \"golang.org/x/crypto/x509roots/fallback\"\n)\n\nfunc main() {\n\tresponse, err := http.Get(\"https://api.example.com/rates\")\n\t...\n}",
			},
		},
	}
}

func (missingRootCAsRule) RunPackage(ctx *PackageContext) ([]PackageFinding, error) {
	if ctx == nil || ctx.Info() == nil || ctx.Package() == nil || ctx.FileSet() == nil {
		return nil, fmt.Errorf("%s requires type information", missingRootCAsID)
	}
	mainFile, mainFunction := programMainFunction(ctx)
	if mainFunction == nil {
		return []PackageFinding{}, nil
	}
	value, err := ctx.ProgramValue(
		missingRootCAsID,
		func() (any, error) {
			// ProgramValue fails without a program, so the packages exist.
			views, _ := ctx.ProgramPackages()
			return analyzeRootCAPrograms(views)
		},
	)
	if err != nil {
		return nil, err
	}
	if !value.(map[string]bool)[ctx.Package().Path()] {
		return []PackageFinding{}, nil
	}
	range_, err := mainFile.Range(mainFunction.Name)
	if err != nil {
		return nil, err
	}
	return []PackageFinding{
		{
			File: mainFile,
			Finding: Finding{
				MessageKey: missingRootCAsID,
				Message: "this program makes TLS client connections without embedding root certificates, so they fail where the host has none",
				Range: range_,
				Help: "add import _ \"" +
					x509RootsFallbackPath +
					"\" to this main package, or ship an image with CA certificates",
			},
		},
	}, nil
}

// analyzeRootCAPrograms returns the import paths of the main packages whose
// programs reach the TLS client handshake without importing the fallback
// root bundle.
func analyzeRootCAPrograms(views []PackageDependency) (map[string]bool, error) {
	selected, byTypes, err := selectProgramPackages(views)
	if err != nil || selected == nil {
		return map[string]bool{}, err
	}
	result := make(map[string]bool)
	fileSet := selected[0].FileSet()
	for _, view := range selected {
		if view.Package().Name() != "main" || view.Package().Scope().Lookup("main") == nil {
			continue
		}
		closure := importClosure(view.Package())
		paths := make([]string, 0, len(closure))
		for _, package_ := range closure {
			paths = append(paths, package_.Path())
		}
		if !slices.Contains(paths, "crypto/tls") ||
			slices.Contains(paths, x509RootsFallbackPath) {
			continue
		}
		analysis := mainProgramAnalysis(fileSet, byTypes, view)
		for function := range analysis.Reachable {
			if tlsClientEntry(function, analysis.CallGraph.Nodes[function]) {
				result[view.Package().Path()] = true
				break
			}
		}
	}
	return result, nil
}

// tlsClientEntry reports a reached function through which a program opens
// a TLS client connection: net/http's (*Client).do or a RoundTrip method
// called from outside net/http, or crypto/tls's Client, Dial, DialWithDialer,
// QUICClient, (*Dialer).Dial or (*Dialer).DialContext called from outside
// crypto/tls and net/http.
// net/http's HTTP/2 transport dials crypto/tls through its own
// configuration, which rapid type analysis reaches in any program that
// serves HTTP, so those calls alone do not count.
func tlsClientEntry(function *ssa.Function, node *callgraph.Node) bool {
	if function.Pkg == nil {
		return false
	}
	receiver := function.Signature.Recv() != nil
	switch function.Pkg.Pkg.Path() {
	case "net/http":
		// http.Client requests go through (*Client).do. A RoundTrip method
		// called from outside net/http, such as by httputil.ReverseProxy or
		// through http.DefaultTransport.RoundTrip, sends a request too;
		// net/http's own server code reaches its transports' RoundTrip in
		// rapid type analysis without sending anything.
		return receiver &&
			(function.Name() == "do" ||
				function.Name() == "RoundTrip" && calledFromProgram(node))
	case "crypto/tls":
		switch function.Name() {
		case "Client", "DialWithDialer", "QUICClient":
			return !receiver && calledFromProgram(node)
		case "Dial":
			return calledFromProgram(node)
		case "DialContext":
			return receiver && calledFromProgram(node)
		}
	}
	return false
}

// calledFromProgram reports whether a function has a caller outside
// crypto/tls, net/http and net/http's internal packages; net/http/httputil
// counts as program code. A synthetic wrapper without a package, such as a
// bound method value, a pointer or promotion wrapper, or a method
// expression thunk, is judged by its own callers.
func calledFromProgram(node *callgraph.Node) bool {
	return calledFromProgramVia(node, make(map[*callgraph.Node]bool))
}

func calledFromProgramVia(node *callgraph.Node, visited map[*callgraph.Node]bool) bool {
	if visited[node] {
		return false
	}
	visited[node] = true
	for _, edge := range node.In {
		caller := edge.Caller.Func
		if caller.Pkg == nil {
			if calledFromProgramVia(edge.Caller, visited) {
				return true
			}
			continue
		}
		path := caller.Pkg.Pkg.Path()
		if path != "crypto/tls" &&
			path != "net/http" &&
			!strings.HasPrefix(path, "net/http/internal/") {
			return true
		}
	}
	return false
}
