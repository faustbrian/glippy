package rules

import (
	"fmt"
	"go/ast"
	"go/types"

	"golang.org/x/tools/go/types/typeutil"
)

type callWithoutContextRule struct{}

// NewCallWithoutContextRule constructs the rule for standard library calls
// that have a variant taking a context.
func NewCallWithoutContextRule() Rule {
	return callWithoutContextRule{}
}

// contextVariants maps each standard library function or method without a
// context to the call that takes one.
var contextVariants = map[string]string{
	"net/http.Get": "http.NewRequestWithContext and Client.Do",
	"net/http.Head": "http.NewRequestWithContext and Client.Do",
	"net/http.Post": "http.NewRequestWithContext and Client.Do",
	"net/http.PostForm": "http.NewRequestWithContext and Client.Do",
	"net/http.NewRequest": "http.NewRequestWithContext",
	"net/http/httptest.NewRequest": "httptest.NewRequestWithContext",
	"(*net/http.Client).Get": "http.NewRequestWithContext and Client.Do",
	"(*net/http.Client).Head": "http.NewRequestWithContext and Client.Do",
	"(*net/http.Client).Post": "http.NewRequestWithContext and Client.Do",
	"(*net/http.Client).PostForm": "http.NewRequestWithContext and Client.Do",
	"net.Dial": "(*net.Dialer).DialContext",
	"net.DialTimeout": "(*net.Dialer).DialContext",
	"(*net.Dialer).Dial": "(*net.Dialer).DialContext",
	"net.Listen": "(*net.ListenConfig).Listen",
	"net.ListenPacket": "(*net.ListenConfig).ListenPacket",
	"net.LookupAddr": "(*net.Resolver).LookupAddr",
	"net.LookupCNAME": "(*net.Resolver).LookupCNAME",
	"net.LookupHost": "(*net.Resolver).LookupHost",
	"net.LookupIP": "(*net.Resolver).LookupIP",
	"net.LookupMX": "(*net.Resolver).LookupMX",
	"net.LookupNS": "(*net.Resolver).LookupNS",
	"net.LookupPort": "(*net.Resolver).LookupPort",
	"net.LookupSRV": "(*net.Resolver).LookupSRV",
	"net.LookupTXT": "(*net.Resolver).LookupTXT",
	"crypto/tls.Dial": "(*tls.Dialer).DialContext",
	"crypto/tls.DialWithDialer": "(*tls.Dialer).DialContext",
	"(*crypto/tls.Dialer).Dial": "(*tls.Dialer).DialContext",
	"(*crypto/tls.Conn).Handshake": "(*tls.Conn).HandshakeContext",
	"os/exec.Command": "exec.CommandContext",
}

func (callWithoutContextRule) Metadata() Metadata {
	includeTestsDefault := BooleanOption(false)
	return Metadata{
		ID: "call-without-context",
		Summary: "detects standard library network and process calls that cannot be canceled",
		Documentation: "http.Get, http.NewRequest, httptest.NewRequest, net.Dial, net.LookupHost, exec.Command and their relatives run without a context, so a canceled request, an expired deadline or a shutdown cannot stop them; a slow server or a hung process holds the goroutine until its own timeout, if it has one. Each has a variant that takes a context: http.NewRequestWithContext with Client.Do, httptest.NewRequestWithContext, (*net.Dialer).DialContext, (*net.ListenConfig).Listen, the (*net.Resolver) lookup methods, (*tls.Dialer).DialContext, (*tls.Conn).HandshakeContext and exec.CommandContext. The rule reports a call of the context-free form. Database calls are database-call-without-context's. The rule is modeled on golangci-lint's noctx; unlike noctx it leaves database/sql to that rule and skips test files unless include-tests is set.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		Options: []OptionMetadata{
			{
				Name: "include-tests",
				Summary: "report context-free calls in files whose base name ends in _test.go",
				Kind: OptionBoolean,
				Default: &includeTestsDefault,
			},
		},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeCallExpr},
		Categories: []Category{CategoryCorrectness},
		KnownLimitations: []string{
			"Test files are excluded by default; include-tests enables the rule for tests.",
			"A call is reported even where no context exists, such as in main before one is created; pass context.Background() to the context variant there.",
			"Method values and functions passed by reference are not followed.",
			"http.NewRequest and httptest.NewRequest are reported even when the request later gets a context through WithContext or Clone.",
		},
		Examples: []Example{
			{
				Title: "Make the request cancelable",
				Incorrect: "response, err := http.Get(url)",
				Correct: "request, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)\nif err != nil {\n\treturn err\n}\nresponse, err := client.Do(request)",
			},
		},
	}
}

func (callWithoutContextRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	call, ok := node.(*ast.CallExpr)
	if !ok {
		return nil, fmt.Errorf("call-without-context requires a call expression")
	}
	if ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf("call-without-context requires type information")
	}
	includeTests, found := ctx.BooleanOption("include-tests")
	if !found {
		return nil, fmt.Errorf("call-without-context requires the include-tests option")
	}
	if !includeTests && isTestFilePath(ctx.File().Path()) {
		return nil, nil
	}
	function, _ := typeutil.Callee(ctx.Info(), call).(*types.Func)
	if function == nil {
		return nil, nil
	}
	variant, found := contextVariants[function.FullName()]
	if !found {
		return nil, nil
	}
	range_, err := ctx.Range(call.Fun)
	if err != nil {
		return nil, err
	}
	return []Finding{
		{
			MessageKey: "call-without-context",
			Message: function.Name() +
				" runs without a context, so cancellation cannot stop it",
			Range: range_,
			Help: "use " + variant + " and pass the caller's context",
		},
	}, nil
}
