package analysis

import (
	"go/token"
	"go/types"
	"runtime"
	"slices"
	"testing"

	"github.com/faustbrian/glippy/internal/contracts"
	"github.com/faustbrian/glippy/internal/rules"
	"golang.org/x/tools/go/packages"
)

func TestNativeEffectFactsUseStableCrossLoadFunctionIdentity(t *testing.T) {
	t.Parallel()

	first := effectTestFunction("example.com/project/terminate", "Now")
	second := effectTestFunction("example.com/project/terminate", "Now")
	other := effectTestFunction("example.com/project/terminate", "Later")
	facts := newNativeEffectFacts()
	facts.noReturns[stableFunctionIdentity(first)] = struct{}{}
	if !facts.noReturn(second) {
		t.Fatal("effect fact did not survive an independent type identity")
	}
	if facts.noReturn(other) {
		t.Fatal("effect fact matched another function")
	}
}

func TestNativeTestingSkipFactsUseStableCrossLoadFunctionIdentity(t *testing.T) {
	t.Parallel()

	first := effectTestFunction("example.com/project/terminate", "Skip")
	second := effectTestFunction("example.com/project/terminate", "Skip")
	other := effectTestFunction("example.com/project/terminate", "Stop")
	facts := newNativeEffectFacts()
	facts.testingSkips[stableFunctionIdentity(first)] = struct{}{}
	if !facts.testingSkip(second) {
		t.Fatal("testing-skip effect fact did not survive an independent type identity")
	}
	if facts.testingSkip(other) {
		t.Fatal("testing-skip effect fact matched another function")
	}
	if !cloneNativeEffectFacts(facts).testingSkip(second) {
		t.Fatal("testing-skip effect fact did not survive cloning")
	}
}

func TestNativeTestingFailureFactsUseStableCrossLoadFunctionIdentity(t *testing.T) {
	t.Parallel()

	first := effectTestFunction("example.com/project/terminate", "Fatal")
	second := effectTestFunction("example.com/project/terminate", "Fatal")
	other := effectTestFunction("example.com/project/terminate", "Stop")
	facts := newNativeEffectFacts()
	facts.testingFailures[stableFunctionIdentity(first)] = struct{}{}
	if !facts.testingFailure(second) {
		t.Fatal("testing-failure effect fact did not survive an independent type identity")
	}
	if facts.testingFailure(other) {
		t.Fatal("testing-failure effect fact matched another function")
	}
	if !cloneNativeEffectFacts(facts).testingFailure(second) {
		t.Fatal("testing-failure effect fact did not survive cloning")
	}
}

func TestTestingSkipFactsIntersectPackageVariants(t *testing.T) {
	t.Parallel()

	first := effectTestFunction("example.com/project/terminate", "Skip")
	second := effectTestFunction("example.com/project/terminate", "Skip")
	analysis := &noReturnAnalysis{
		definitions: map[*types.Func]*noReturnDefinition{
			first: {noReturn: true, testingSkip: true},
			second: {noReturn: true},
		},
	}
	facts := newNativeEffectFacts()
	facts.addNoReturns(analysis)
	if facts.testingSkip(first) {
		t.Fatal("testing-skip fact survived a disagreeing package variant")
	}

	analysis.definitions[second].testingSkip = true
	facts = newNativeEffectFacts()
	facts.addNoReturns(analysis)
	if !facts.testingSkip(first) {
		t.Fatal("testing-skip fact was lost across agreeing package variants")
	}
}

func TestTestingFailureFactsIntersectPackageVariants(t *testing.T) {
	t.Parallel()

	first := effectTestFunction("example.com/project/terminate", "Fatal")
	second := effectTestFunction("example.com/project/terminate", "Fatal")
	analysis := &noReturnAnalysis{
		definitions: map[*types.Func]*noReturnDefinition{
			first: {noReturn: true, testingFailure: true},
			second: {noReturn: true},
		},
	}
	facts := newNativeEffectFacts()
	facts.addNoReturns(analysis)
	if facts.testingFailure(first) {
		t.Fatal("testing-failure fact survived a disagreeing package variant")
	}

	analysis.definitions[second].testingFailure = true
	facts = newNativeEffectFacts()
	facts.addNoReturns(analysis)
	if !facts.testingFailure(first) {
		t.Fatal("testing-failure fact was lost across agreeing package variants")
	}
}

func TestNativeProcessExitFactsUseStableCrossLoadFunctionIdentity(t *testing.T) {
	t.Parallel()

	first := effectTestFunction("example.com/project/terminate", "Die")
	second := effectTestFunction("example.com/project/terminate", "Die")
	other := effectTestFunction("example.com/project/terminate", "Stop")
	facts := newNativeEffectFacts()
	facts.processExits[stableFunctionIdentity(first)] = struct{}{}
	if !facts.processExit(second) {
		t.Fatal("process-exit effect fact did not survive an independent type identity")
	}
	if facts.processExit(other) {
		t.Fatal("process-exit effect fact matched another function")
	}
	if !cloneNativeEffectFacts(facts).processExit(second) {
		t.Fatal("process-exit effect fact did not survive cloning")
	}
	if (*nativeEffectFacts)(nil).processExit(second) {
		t.Fatal("missing effect facts reported a process exit")
	}
}

func TestProcessExitFactsIntersectPackageVariants(t *testing.T) {
	t.Parallel()

	first := effectTestFunction("example.com/project/terminate", "Die")
	second := effectTestFunction("example.com/project/terminate", "Die")
	analysis := &noReturnAnalysis{
		definitions: map[*types.Func]*noReturnDefinition{
			first: {noReturn: true, processExit: true},
			second: {noReturn: true},
		},
	}
	facts := newNativeEffectFacts()
	facts.processExits[stableFunctionIdentity(first)] = struct{}{}
	facts.addNoReturns(analysis)
	if facts.processExit(first) {
		t.Fatal("process-exit fact survived a disagreeing package variant")
	}

	analysis.definitions[second].processExit = true
	facts = newNativeEffectFacts()
	facts.addNoReturns(analysis)
	if !facts.processExit(first) {
		t.Fatal("process-exit fact was lost across agreeing package variants")
	}
}

// TestProcessExitsAreAuthoritativeOnlyForRealExits covers the calls
// that end the process and close look-alikes that do not: a panic, which
// a deferred call may recover, leaving the goroutine and a testing stop
// leave code running.
func TestProcessExitsAreAuthoritativeOnlyForRealExits(t *testing.T) {
	t.Parallel()

	for _, function := range
		[]*types.Func{
			effectTestFunction("os", "Exit"),
			effectTestFunction("syscall", "Exit"),
			effectTestFunction("log", "Fatal"),
			effectTestFunction("log", "Fatalf"),
			effectTestFunction("log", "Fatalln"),
			effectTestMethod("log", "Logger", "Fatal"),
			effectTestMethod("log", "Logger", "Fatalln"),
		} {
		if !isAuthoritativeProcessExit(function) {
			t.Errorf("%s does not exit the process", function.FullName())
		}
	}
	for _, function := range
		[]*types.Func{
			nil,
			types.NewFunc(
				token.NoPos,
				nil,
				"Exit",
				types.NewSignatureType(nil, nil, nil, nil, nil, false),
			),
			effectTestMethod("os", "Process", "Exit"),
			effectTestMethod("syscall", "Process", "Exit"),
			effectTestFunction("os", "Getpid"),
			effectTestFunction("runtime", "Goexit"),
			effectTestFunction("log", "Panic"),
			effectTestFunction("log", "Print"),
			effectTestMethod("testing", "T", "Fatal"),
			effectTestFunction("example.com/log", "Fatal"),
		} {
		if isAuthoritativeProcessExit(function) {
			t.Errorf("%v exits the process", function)
		}
	}
}

func TestTestingFailureMethodsAreAuthoritativeNoReturnCalls(t *testing.T) {
	t.Parallel()

	for _, name := range []string{"FailNow", "Fatal", "Fatalf"} {
		failure := effectTestMethod("testing", "T", name)
		if !isAuthoritativeNoReturn(failure) || !isAuthoritativeTestingFailure(failure) {
			t.Fatalf("testing.T.%s was not classified as a testing failure", name)
		}
	}
	for _, name := range []string{"Skip", "Skipf", "SkipNow", "Error", "Fail"} {
		nonFailure := effectTestMethod("testing", "T", name)
		if isAuthoritativeTestingFailure(nonFailure) {
			t.Fatalf("testing.T.%s was classified as a testing failure", name)
		}
	}
	lookalike := effectTestMethod("example.com/testing", "T", "Fatal")
	if isAuthoritativeNoReturn(lookalike) || isAuthoritativeTestingFailure(lookalike) {
		t.Fatal("testing failure lookalike was classified as authoritative")
	}
	for _, packagePath := range
		[]string{"github.com/onsi/ginkgo", "github.com/onsi/ginkgo/v2"} {
		failure := effectTestGinkgoFunction(packagePath, "Fail")
		if !isAuthoritativeNoReturn(failure) || !isAuthoritativeTestingFailure(failure) {
			t.Fatalf("%s.Fail was not classified as a testing failure", packagePath)
		}
		lookalike := effectTestFunction(packagePath, "Failf")
		if isAuthoritativeNoReturn(lookalike) || isAuthoritativeTestingFailure(lookalike) {
			t.Fatalf("%s.Failf was classified as a testing failure", packagePath)
		}
		wrongSignature := effectTestFunction(packagePath, "Fail")
		if isAuthoritativeNoReturn(wrongSignature) ||
			isAuthoritativeTestingFailure(wrongSignature) {
			t.Fatalf(
				"%s.Fail with the wrong signature was classified as a testing failure",
				packagePath,
			)
		}
	}
}

func TestGinkgoSkipIsAnAuthoritativeTestingTermination(t *testing.T) {
	t.Parallel()

	for _, packagePath := range
		[]string{"github.com/onsi/ginkgo", "github.com/onsi/ginkgo/v2"} {
		skip := effectTestGinkgoFunction(packagePath, "Skip")
		if !isAuthoritativeNoReturn(skip) || !isAuthoritativeTestingSkip(skip) {
			t.Fatalf(
				"%s.Skip was not classified as an authoritative testing termination",
				packagePath,
			)
		}
		lookalike := effectTestFunction(packagePath, "Skipf")
		if isAuthoritativeNoReturn(lookalike) || isAuthoritativeTestingSkip(lookalike) {
			t.Fatalf(
				"%s.Skipf was classified as an authoritative testing termination",
				packagePath,
			)
		}
		wrongSignature := effectTestFunction(packagePath, "Skip")
		if isAuthoritativeNoReturn(wrongSignature) ||
			isAuthoritativeTestingSkip(wrongSignature) {
			t.Fatalf(
				"%s.Skip with the wrong signature was classified as a testing termination",
				packagePath,
			)
		}
	}
	other := effectTestFunction("example.com/ginkgo", "Skip")
	if isAuthoritativeNoReturn(other) || isAuthoritativeTestingSkip(other) {
		t.Fatal("non-Ginkgo Skip was classified as an authoritative testing termination")
	}
}

func TestNativeEffectFactDigestIsOrderedAndContentSensitive(t *testing.T) {
	t.Parallel()

	first := newNativeEffectFacts()
	first.noReturns["z"] = struct{}{}
	first.noReturns["a"] = struct{}{}
	first.testingSkips["z-skip"] = struct{}{}
	first.testingSkips["a-skip"] = struct{}{}
	first.testingFailures["z-failure"] = struct{}{}
	first.testingFailures["a-failure"] = struct{}{}
	second := newNativeEffectFacts()
	second.noReturns["a"] = struct{}{}
	second.noReturns["z"] = struct{}{}
	second.testingSkips["a-skip"] = struct{}{}
	second.testingSkips["z-skip"] = struct{}{}
	second.testingFailures["a-failure"] = struct{}{}
	second.testingFailures["z-failure"] = struct{}{}
	first.processExits["z-exit"] = struct{}{}
	first.processExits["a-exit"] = struct{}{}
	second.processExits["a-exit"] = struct{}{}
	second.processExits["z-exit"] = struct{}{}
	first.parameters["function"] = map[int]rules.ParameterEffectSummary{
		1: {
			Known: true,
			Always: true,
			Kinds: rules.ParameterEffectTransfer,
			GuaranteedKinds: rules.ParameterEffectTransfer,
		},
		0: {Known: true},
	}
	second.parameters["function"] = map[int]rules.ParameterEffectSummary{
		0: {Known: true},
		1: {
			Known: true,
			Always: true,
			Kinds: rules.ParameterEffectTransfer,
			GuaranteedKinds: rules.ParameterEffectTransfer,
		},
	}
	first.receivers["method"] = rules.ParameterEffectSummary{
		Known: true,
		Always: true,
		Kinds: rules.ParameterEffectClose,
		GuaranteedKinds: rules.ParameterEffectClose,
	}
	second.receivers["method"] = rules.ParameterEffectSummary{
		Known: true,
		Always: true,
		Kinds: rules.ParameterEffectClose,
		GuaranteedKinds: rules.ParameterEffectClose,
	}
	first.writerBorrows["writer"] = map[int]struct{}{1: {}, 0: {}}
	second.writerBorrows["writer"] = map[int]struct{}{0: {}, 1: {}}
	first.noOpCloses["no-op-close"] = struct{}{}
	second.noOpCloses["no-op-close"] = struct{}{}
	first.results["function"] = map[int]rules.NilState{
		1: rules.NilStateNil,
		0: rules.NilStateNonNil,
	}
	second.results["function"] = map[int]rules.NilState{
		0: rules.NilStateNonNil,
		1: rules.NilStateNil,
	}
	first.cleanupManaged["function"] = map[int]struct{}{1: {}, 0: {}}
	second.cleanupManaged["function"] = map[int]struct{}{0: {}, 1: {}}
	first.receiverCopies["method"] = map[int]struct{}{1: {}, 0: {}}
	second.receiverCopies["method"] = map[int]struct{}{0: {}, 1: {}}
	changed := newNativeEffectFacts()
	changed.noReturns["a"] = struct{}{}
	if first.digest() != second.digest() {
		t.Fatal("effect fact digest depends on insertion order")
	}
	if first.digest() == changed.digest() {
		t.Fatal("effect fact digest ignored a summary change")
	}
	changed = cloneNativeEffectFacts(first)
	delete(changed.testingSkips, "a-skip")
	if first.digest() == changed.digest() {
		t.Fatal("effect fact digest ignored a testing-skip change")
	}
	changed = cloneNativeEffectFacts(first)
	delete(changed.testingFailures, "a-failure")
	if first.digest() == changed.digest() {
		t.Fatal("effect fact digest ignored a testing-failure change")
	}
	changed = cloneNativeEffectFacts(first)
	delete(changed.processExits, "a-exit")
	if first.digest() == changed.digest() {
		t.Fatal("effect fact digest ignored a process-exit change")
	}
	changed = cloneNativeEffectFacts(first)
	delete(changed.processExits, "a-exit")
	changed.recovererFactories["a-exit"] = struct{}{}
	if first.digest() == changed.digest() {
		t.Fatal("effect fact digest confused a process exit with a recover-handler factory")
	}
	changed = cloneNativeEffectFacts(first)
	changed.parameters["function"][1] = rules.ParameterEffectSummary{
		Known: true,
		Always: true,
		Kinds: rules.ParameterEffectClose,
		GuaranteedKinds: rules.ParameterEffectClose,
	}
	if first.digest() == changed.digest() {
		t.Fatal("effect fact digest ignored a parameter effect change")
	}
	changed = cloneNativeEffectFacts(first)
	delete(changed.receivers, "method")
	if first.digest() == changed.digest() {
		t.Fatal("effect fact digest ignored a receiver effect change")
	}
	changed = cloneNativeEffectFacts(first)
	delete(changed.writerBorrows["writer"], 1)
	if first.digest() == changed.digest() {
		t.Fatal("effect fact digest ignored a writer-borrow change")
	}
	changed = cloneNativeEffectFacts(first)
	delete(changed.noOpCloses, "no-op-close")
	if first.digest() == changed.digest() {
		t.Fatal("effect fact digest ignored a no-op close change")
	}
	changed = cloneNativeEffectFacts(first)
	summary := changed.parameters["function"][1]
	summary.GuaranteedKinds = 0
	changed.parameters["function"][1] = summary
	if first.digest() == changed.digest() {
		t.Fatal("effect fact digest ignored independently guaranteed effects")
	}
	changed = cloneNativeEffectFacts(first)
	summary = changed.parameters["function"][1]
	summary.Rebound = true
	changed.parameters["function"][1] = summary
	if first.digest() == changed.digest() {
		t.Fatal("effect fact digest ignored a rebound parameter hand-off")
	}
	changed = cloneNativeEffectFacts(first)
	summary = changed.parameters["function"][1]
	summary.OnlyReadsThrough = true
	changed.parameters["function"][1] = summary
	if first.digest() == changed.digest() {
		t.Fatal("effect fact digest ignored a read-only pointer parameter")
	}
	changed = cloneNativeEffectFacts(first)
	summary = changed.parameters["function"][1]
	summary.OnlyBorrowsThrough = true
	changed.parameters["function"][1] = summary
	if first.digest() == changed.digest() {
		t.Fatal("effect fact digest ignored a borrowed pointee")
	}
	changed = cloneNativeEffectFacts(first)
	summary = changed.receivers["method"]
	summary.Rebound = true
	changed.receivers["method"] = summary
	if first.digest() == changed.digest() {
		t.Fatal("effect fact digest ignored a rebound receiver hand-off")
	}
	changed = cloneNativeEffectFacts(first)
	changed.returns["function"] = map[returnStateKey]rules.ReturnStateSummary{
		{
			value: 0,
			error: 1,
		}: {WhenErrorNil: rules.NilStateNonNil, WhenErrorNonNil: rules.NilStateNil},
	}
	if first.digest() == changed.digest() {
		t.Fatal("effect fact digest ignored a return-state change")
	}
	changed = cloneNativeEffectFacts(first)
	changed.results["function"] = map[int]rules.NilState{0: rules.NilStateNil}
	if first.digest() == changed.digest() {
		t.Fatal("effect fact digest ignored a result-state change")
	}
	changed = cloneNativeEffectFacts(first)
	changed.mustUse["function"] = map[int]struct{}{0: {}}
	if first.digest() == changed.digest() {
		t.Fatal("effect fact digest ignored a must-use change")
	}
	changed = cloneNativeEffectFacts(first)
	changed.blocking["function"] = struct{}{}
	if first.digest() == changed.digest() {
		t.Fatal("effect fact digest ignored a blocking change")
	}
	changed = cloneNativeEffectFacts(first)
	changed.aliases["function"] = map[returnAliasKey]struct{}{{result: 0, argument: 0}: {}}
	if first.digest() == changed.digest() {
		t.Fatal("effect fact digest ignored a return-alias change")
	}
	changed = cloneNativeEffectFacts(first)
	delete(changed.cleanupManaged["function"], 1)
	if first.digest() == changed.digest() {
		t.Fatal("effect fact digest ignored a cleanup-managed result change")
	}
	changed = cloneNativeEffectFacts(first)
	delete(changed.receiverCopies["method"], 1)
	if first.digest() == changed.digest() {
		t.Fatal("effect fact digest ignored a receiver-copy result change")
	}
	changed = cloneNativeEffectFacts(first)
	changed.cleanupManaged["method"] = changed.receiverCopies["method"]
	delete(changed.receiverCopies, "method")
	if first.digest() == changed.digest() {
		t.Fatal("effect fact digest conflated receiver copies with cleanup-managed results")
	}
}

func TestNativeParameterEffectsUseStableCrossLoadFunctionIdentity(t *testing.T) {
	t.Parallel()

	first := effectTestFunction("example.com/project/resource", "Consume")
	second := effectTestFunction("example.com/project/resource", "Consume")
	facts := newNativeEffectFacts()
	facts.parameters[stableFunctionIdentity(first)] = map[int]rules.ParameterEffectSummary{
		0: {Known: true, Always: true, Kinds: rules.ParameterEffectClose},
	}
	if summary := facts.ParameterEffect(second, 0);
		!summary.GuaranteesAny(rules.ParameterEffectClose) {
		t.Fatalf(
			"parameter effect did not survive an independent type identity: %#v",
			summary,
		)
	}
	if summary := facts.ParameterEffect(second, 1); summary.Known {
		t.Fatalf("parameter effect matched another parameter: %#v", summary)
	}
}

func TestNativeWriterBorrowsUseStableCrossLoadFunctionIdentity(t *testing.T) {
	t.Parallel()

	first := effectTestFunction("example.com/project/output", "Display")
	second := effectTestFunction("example.com/project/output", "Display")
	facts := newNativeEffectFacts()
	facts.writerBorrows[stableFunctionIdentity(first)] = map[int]struct{}{0: {}}
	if !facts.WriterBorrow(second, 0) {
		t.Fatal("writer borrow did not survive an independent type identity")
	}
	if facts.WriterBorrow(second, 1) {
		t.Fatal("writer borrow matched another parameter")
	}
}

func TestWriterBorrowFactsIntersectPackageVariants(t *testing.T) {
	t.Parallel()

	first := effectTestFunction("example.com/project/output", "Display")
	second := effectTestFunction("example.com/project/output", "Display")
	analysis := &writerBorrowAnalysis{
		ordered: []*writerBorrowDefinition{{function: first}, {function: second}},
		borrows: map[*types.Func]map[int]bool{first: {0: true}},
	}
	facts := newNativeEffectFacts()
	facts.addWriterBorrows(analysis)
	if facts.WriterBorrow(first, 0) {
		t.Fatal("writer borrow survived a disagreeing package variant")
	}

	analysis.borrows[second] = map[int]bool{0: true}
	facts = newNativeEffectFacts()
	facts.addWriterBorrows(analysis)
	if !facts.WriterBorrow(second, 0) {
		t.Fatal("writer borrow was lost across agreeing package variants")
	}
}

func TestNativeReceiverEffectsUseStableCrossLoadMethodIdentity(t *testing.T) {
	t.Parallel()

	first := effectTestMethod("example.com/project/resource", "Resource", "Shutdown")
	second := effectTestMethod("example.com/project/resource", "Resource", "Shutdown")
	other := effectTestMethod("example.com/project/resource", "Resource", "Observe")
	facts := newNativeEffectFacts()
	facts.receivers[stableFunctionIdentity(first)] = rules.ParameterEffectSummary{
		Known: true,
		Always: true,
		Kinds: rules.ParameterEffectClose,
		GuaranteedKinds: rules.ParameterEffectClose,
	}
	if summary := facts.ReceiverEffect(second);
		!summary.GuaranteesAny(rules.ParameterEffectClose) {
		t.Fatalf(
			"receiver effect did not survive an independent type identity: %#v",
			summary,
		)
	}
	if summary := facts.ReceiverEffect(other); summary.Known {
		t.Fatalf("receiver effect matched another method: %#v", summary)
	}
}

// TestStandardLibraryReceiverEffectsCloseHTTPServers pins the exact keyed
// model for (*net/http.Server).Shutdown and Close: each closes its
// receiver, with or without loaded facts, while another method of the
// server and a same-named method of another package stay unknown
// (DEVELOP-7519).
func TestStandardLibraryReceiverEffectsCloseHTTPServers(t *testing.T) {
	t.Parallel()

	loaded := newNativeEffectFacts()
	for _, name := range []string{"Shutdown", "Close"} {
		method := effectTestMethod("net/http", "Server", name)
		for _, facts := range []*nativeEffectFacts{nil, loaded} {
			if summary := facts.ReceiverEffect(method);
				!summary.GuaranteesAny(rules.ParameterEffectClose) ||
					summary.GuaranteesAny(rules.ParameterEffectTransfer) {
				t.Fatalf("%s receiver effect = %#v", method.FullName(), summary)
			}
		}
	}
	for _, method := range
		[]*types.Func{
			effectTestMethod("net/http", "Server", "ListenAndServe"),
			effectTestMethod("net/http", "Client", "Shutdown"),
			effectTestMethod("example.com/project/http", "Server", "Shutdown"),
			effectTestFunction("net/http", "Shutdown"),
			types.NewFunc(
				token.NoPos,
				nil,
				"Close",
				types.NewSignatureType(nil, nil, nil, nil, nil, false),
			),
			nil,
		} {
		for _, facts := range []*nativeEffectFacts{nil, loaded} {
			if summary := facts.ReceiverEffect(method); summary.Known {
				t.Fatalf("%v receiver effect = %#v", method, summary)
			}
		}
	}
}

func TestConventionalCloseMethodAcceptsBuiltInErrorResult(t *testing.T) {
	t.Parallel()

	package_ := types.NewPackage("example.com/project/resource", "resource")
	named := types.NewNamed(
		types.NewTypeName(token.NoPos, package_, "Resource", nil),
		types.NewStruct(nil, nil),
		nil,
	)
	receiver := types.NewVar(token.NoPos, package_, "receiver", types.NewPointer(named))
	results := types.NewTuple(
		types.NewVar(token.NoPos, package_, "", types.Universe.Lookup("error").Type()),
	)
	signature := types.NewSignatureType(receiver, nil, nil, nil, results, false)
	function := types.NewFunc(token.NoPos, package_, "Close", signature)
	if !conventionalCloseMethod(function, signature) {
		t.Fatal("built-in error result was not recognized as a conventional close method")
	}
}

func TestNativeNoOpClosesUseStableCrossLoadMethodIdentity(t *testing.T) {
	t.Parallel()

	first := effectTestCloseMethod("example.com/project/resource", "Resource")
	second := effectTestCloseMethod("example.com/project/resource", "Resource")
	other := effectTestCloseMethod("example.com/project/resource", "Other")
	facts := newNativeEffectFacts()
	facts.noOpCloses[stableFunctionIdentity(first)] = struct{}{}
	if !facts.NoOpClose(second) {
		t.Fatal("no-op close did not survive an independent type identity")
	}
	if facts.NoOpClose(other) {
		t.Fatal("no-op close matched another receiver type")
	}
}

func TestNoOpCloseFactsIntersectPackageVariants(t *testing.T) {
	t.Parallel()

	first := effectTestCloseMethod("example.com/project/resource", "Resource")
	second := effectTestCloseMethod("example.com/project/resource", "Resource")
	analysis := &parameterEffectAnalysis{
		definitions: map[*types.Func]*parameterEffectDefinition{
			first: {
				signature: first.Type().(*types.Signature),
				closeMethod: true,
				noOpClose: true,
			},
			second: {signature: second.Type().(*types.Signature), closeMethod: true},
		},
	}
	facts := newNativeEffectFacts()
	facts.addParameterEffects(analysis)
	if facts.NoOpClose(first) {
		t.Fatal("no-op close survived a disagreeing package variant")
	}

	analysis.definitions[second].noOpClose = true
	facts = newNativeEffectFacts()
	facts.addParameterEffects(analysis)
	if !facts.NoOpClose(second) {
		t.Fatal("no-op close was lost across agreeing package variants")
	}
}

func TestReceiverEffectFactsIntersectPackageVariants(t *testing.T) {
	t.Parallel()

	first := effectTestMethod("example.com/project/resource", "Resource", "Shutdown")
	second := effectTestMethod("example.com/project/resource", "Resource", "Shutdown")
	closeSummary := rules.ParameterEffectSummary{
		Known: true,
		Always: true,
		Kinds: rules.ParameterEffectClose,
		GuaranteedKinds: rules.ParameterEffectClose,
	}
	analysis := &parameterEffectAnalysis{
		definitions: map[*types.Func]*parameterEffectDefinition{
			first: {
				signature: first.Type().(*types.Signature),
				receiver: closeSummary,
				receiverBuilt: true,
			},
			second: {
				signature: second.Type().(*types.Signature),
				receiver: rules.ParameterEffectSummary{Known: true},
				receiverBuilt: true,
			},
		},
	}
	facts := newNativeEffectFacts()
	facts.addParameterEffects(analysis)
	if summary := facts.ReceiverEffect(first); summary.Known {
		t.Fatalf("receiver effect survived a disagreeing package variant: %#v", summary)
	}

	analysis.definitions[second].receiver = closeSummary
	facts = newNativeEffectFacts()
	facts.addParameterEffects(analysis)
	if summary := facts.ReceiverEffect(second);
		!summary.GuaranteesAny(rules.ParameterEffectClose) {
		t.Fatalf("receiver effect was lost across agreeing package variants: %#v", summary)
	}
}

func TestNativeReturnStatesUseStableCrossLoadFunctionIdentity(t *testing.T) {
	t.Parallel()

	first := effectTestFunction("example.com/project/value", "Lookup")
	second := effectTestFunction("example.com/project/value", "Lookup")
	facts := newNativeEffectFacts()
	facts.returns[stableFunctionIdentity(first)] = map[returnStateKey]rules.ReturnStateSummary{
		{
			value: 0,
			error: 1,
		}: {WhenErrorNil: rules.NilStateNonNil, WhenErrorNonNil: rules.NilStateNil},
	}
	summary := facts.ReturnState(second, 0, 1)
	if summary.WhenErrorNil != rules.NilStateNonNil ||
		summary.WhenErrorNonNil != rules.NilStateNil {
		t.Fatalf("return state did not survive an independent type identity: %#v", summary)
	}
	if summary := facts.ReturnState(second, 1, 0); summary != (rules.ReturnStateSummary{}) {
		t.Fatalf("return state matched another result pair: %#v", summary)
	}
}

func TestNativeResultStatesUseStableCrossLoadFunctionIdentity(t *testing.T) {
	t.Parallel()

	first := effectTestFunction("example.com/project/value", "Complete")
	second := effectTestFunction("example.com/project/value", "Complete")
	facts := newNativeEffectFacts()
	facts.results[stableFunctionIdentity(first)] = map[int]rules.NilState{0: rules.NilStateNil}
	if state := facts.ResultState(second, 0); state != rules.NilStateNil {
		t.Fatalf("result state did not survive an independent type identity: %v", state)
	}
	if state := facts.ResultState(second, 1); state != rules.NilStateUnknown {
		t.Fatalf("result state matched another result: %v", state)
	}
}

func TestResultStateFactsIntersectPackageVariants(t *testing.T) {
	t.Parallel()

	first := effectTestFunction("example.com/project/value", "Complete")
	second := effectTestFunction("example.com/project/value", "Complete")
	analysis := &returnStateAnalysis{
		definitions: []returnStateDefinition{{function: first}, {function: second}},
		resultStates: map[*types.Func]map[int]rules.NilState{first: {0: rules.NilStateNil}},
	}
	facts := newNativeEffectFacts()
	facts.addResultStates(analysis)
	if state := facts.ResultState(first, 0); state != rules.NilStateUnknown {
		t.Fatalf("result state survived a disagreeing package variant: %v", state)
	}

	analysis.resultStates[second] = map[int]rules.NilState{0: rules.NilStateNil}
	facts = newNativeEffectFacts()
	facts.addResultStates(analysis)
	if state := facts.ResultState(second, 0); state != rules.NilStateNil {
		t.Fatalf("result state was lost across agreeing package variants: %v", state)
	}
}

func TestNativeCleanupManagedResultsUseStableCrossLoadFunctionIdentity(t *testing.T) {
	t.Parallel()

	first := effectTestFunction("example.com/project/resource", "Open")
	second := effectTestFunction("example.com/project/resource", "Open")
	facts := newNativeEffectFacts()
	facts.cleanupManaged[stableFunctionIdentity(first)] = map[int]struct{}{0: {}}
	if !facts.CleanupManagedResult(second, 0) {
		t.Fatal("cleanup-managed result did not survive an independent type identity")
	}
	if facts.CleanupManagedResult(second, 1) {
		t.Fatal("cleanup-managed result matched another result index")
	}
}

func TestCleanupManagedFactsIntersectPackageVariants(t *testing.T) {
	t.Parallel()

	first := effectTestFunction("example.com/project/resource", "Open")
	second := effectTestFunction("example.com/project/resource", "Open")
	analysis := &managedResultAnalysis{
		definitions: []managedResultDefinition{{function: first}, {function: second}},
		summaries: map[*types.Func]map[int]struct{}{first: {0: {}}},
	}
	facts := newNativeEffectFacts()
	facts.addCleanupManagedResults(analysis)
	if facts.CleanupManagedResult(first, 0) {
		t.Fatal("cleanup-managed result survived a disagreeing package variant")
	}
	analysis.summaries[second] = map[int]struct{}{0: {}}
	facts = newNativeEffectFacts()
	facts.addCleanupManagedResults(analysis)
	if !facts.CleanupManagedResult(second, 0) {
		t.Fatal("cleanup-managed result was lost across agreeing package variants")
	}
}

func TestNilEffectFactDigestMatchesEmptyFacts(t *testing.T) {
	t.Parallel()

	var missing *nativeEffectFacts
	if missing.digest() != newNativeEffectFacts().digest() {
		t.Fatal("nil effect facts digest differs from empty facts")
	}
}

func TestReceiverCopyFactsIntersectPackageVariantsAndStayDistinct(t *testing.T) {
	t.Parallel()

	first := effectTestFunction("example.com/project/resource", "With")
	second := effectTestFunction("example.com/project/resource", "With")
	analysis := &managedResultAnalysis{
		definitions: []managedResultDefinition{{}, {function: first}, {function: second}},
		receiverCopies: map[*types.Func]map[int]struct{}{first: {0: {}}},
	}
	var missing *nativeEffectFacts
	missing.addCleanupManagedResults(analysis)
	facts := newNativeEffectFacts()
	facts.addCleanupManagedResults(analysis)
	if facts.ReceiverCopyResult(first, 0) {
		t.Fatal("receiver-copy result survived a disagreeing package variant")
	}
	analysis.receiverCopies[second] = map[int]struct{}{0: {}}
	facts = newNativeEffectFacts()
	facts.addCleanupManagedResults(analysis)
	if !facts.ReceiverCopyResult(second, 0) ||
		facts.ReceiverCopyResult(second, 1) ||
		facts.ReceiverCopyResult(nil, 0) ||
		facts.CleanupManagedResult(second, 0) {
		t.Fatal("receiver-copy fact did not keep its exact identity and kind")
	}
	if !cloneNativeEffectFacts(facts).ReceiverCopyResult(first, 0) {
		t.Fatal("receiver-copy fact was lost by a clone")
	}
}

func TestEffectPathsStayWithinSelectedModuleBoundaries(t *testing.T) {
	t.Parallel()

	prefixes := []string{"example.com/project"}
	if !effectPathWithinModules("example.com/project/internal/stop", prefixes) {
		t.Fatal("same-module effect path was rejected")
	}
	for _, path := range
		[]string{"example.com/projector/stop", "example.com/dependency/stop", "runtime"} {
		if effectPathWithinModules(path, prefixes) {
			t.Fatalf("external effect path %q was accepted", path)
		}
	}
}

func TestEffectModulePrefixesIncludeReachableLocalModulesOnly(t *testing.T) {
	t.Parallel()

	workspace := &packages.Package{
		PkgPath: "example.com/workspace/helper",
		Module: &packages.Module{Path: "example.com/workspace", Main: true},
	}
	replacement := &packages.Package{
		PkgPath: "example.com/replaced/helper",
		Module: &packages.Module{
			Path: "example.com/replaced",
			Replace: &packages.Module{Dir: "/workspace/replaced"},
		},
	}
	thirdParty := &packages.Package{
		PkgPath: "example.com/thirdparty/helper",
		Module: &packages.Module{
			Path: "example.com/thirdparty",
			Dir: "/module-cache/example.com/thirdparty",
		},
	}
	root := &packages.Package{
		PkgPath: "example.com/root",
		Module: &packages.Module{Path: "example.com/root", Main: true},
		Imports: map[string]*packages.Package{
			workspace.PkgPath: workspace,
			replacement.PkgPath: replacement,
			thirdParty.PkgPath: thirdParty,
		},
	}
	prefixes := effectModulePrefixes([]*packages.Package{root})
	want := []string{"example.com/replaced", "example.com/root", "example.com/workspace"}
	if !slices.Equal(prefixes, want) {
		t.Fatalf("effect module prefixes = %q, want %q", prefixes, want)
	}
}

func effectTestFunction(packagePath string, name string) *types.Func {
	package_ := types.NewPackage(packagePath, "terminate")
	signature := types.NewSignatureType(nil, nil, nil, nil, nil, false)
	return types.NewFunc(token.NoPos, package_, name, signature)
}

func effectTestGinkgoFunction(packagePath string, name string) *types.Func {
	package_ := types.NewPackage(packagePath, "ginkgo")
	parameters := types.NewTuple(
		types.NewVar(token.NoPos, package_, "message", types.Typ[types.String]),
		types.NewVar(
			token.NoPos,
			package_,
			"callerSkip",
			types.NewSlice(types.Typ[types.Int]),
		),
	)
	signature := types.NewSignatureType(nil, nil, nil, parameters, nil, true)
	return types.NewFunc(token.NoPos, package_, name, signature)
}

func effectTestMethod(packagePath string, typeName string, name string) *types.Func {
	package_ := types.NewPackage(packagePath, "resource")
	named := types.NewNamed(
		types.NewTypeName(token.NoPos, package_, typeName, nil),
		types.NewStruct(nil, nil),
		nil,
	)
	receiver := types.NewVar(token.NoPos, package_, "receiver", types.NewPointer(named))
	signature := types.NewSignatureType(receiver, nil, nil, nil, nil, false)
	return types.NewFunc(token.NoPos, package_, name, signature)
}

func effectTestCloseMethod(packagePath string, typeName string) *types.Func {
	package_ := types.NewPackage(packagePath, "resource")
	named := types.NewNamed(
		types.NewTypeName(token.NoPos, package_, typeName, nil),
		types.NewStruct(nil, nil),
		nil,
	)
	receiver := types.NewVar(token.NoPos, package_, "receiver", types.NewPointer(named))
	results := types.NewTuple(
		types.NewVar(token.NoPos, package_, "", types.Universe.Lookup("error").Type()),
	)
	signature := types.NewSignatureType(receiver, nil, nil, nil, results, false)
	return types.NewFunc(token.NoPos, package_, "Close", signature)
}

func TestNativeReturnStatesReadStandardLibraryModels(t *testing.T) {
	t.Parallel()

	loaded, err := packages.Load(
		&packages.Config{
			Mode: packages.NeedName | packages.NeedTypes | packages.NeedModule,
		},
		"net",
		"os",
		"sync",
	)
	if err != nil {
		t.Fatal(err)
	}
	lookup := func(path string, names ...string) *types.Func {
		t.Helper()
		for _, package_ := range loaded {
			if package_.PkgPath != path {
				continue
			}
			object := package_.Types.Scope().Lookup(names[0])
			if len(names) == 2 {
				object, _, _ = types.LookupFieldOrMethod(
					types.NewPointer(object.Type()),
					true,
					package_.Types,
					names[1],
				)
			}
			return object.(*types.Func)
		}
		t.Fatalf("package %s is not loaded", path)
		return nil
	}
	modelSet, err := resolveNilabilityModelsFor(runtime.Version(), loaded)
	if err != nil {
		t.Fatal(err)
	}
	open := lookup("os", "Open")
	create := lookup("os", "Create")
	configured := rules.ReturnStateSummary{WhenErrorNil: rules.NilStateNil}
	other := returnStateKey{value: 1, error: 0}
	facts := newNativeEffectFacts()
	facts.returns[stableFunctionIdentity(create)] = map[returnStateKey]rules.ReturnStateSummary{
		{value: 0, error: 1}: configured,
	}
	facts.returns[stableFunctionIdentity(open)] = map[returnStateKey]rules.ReturnStateSummary{
		other: configured,
	}
	facts.addModelReturnStates(modelSet)
	for _, check := range
		[]struct {
			function *types.Func
			want rules.ReturnStateSummary
		}{
			{
				function: open,
				want: rules.ReturnStateSummary{
					WhenErrorNil: rules.NilStateNonNil,
					WhenErrorNonNil: rules.NilStateNil,
					Modeled: true,
				},
			},
			{function: create, want: configured},
			{
				function: lookup("net", "Dial"),
				want: rules.ReturnStateSummary{
					WhenErrorNil: rules.NilStateNonNil,
					Modeled: true,
				},
			},
			{function: lookup("sync", "Map", "Load")},
		} {
		if got := facts.ReturnState(check.function, 0, 1); got != check.want {
			t.Errorf("ReturnState(%s) = %#v, want %#v", check.function, got, check.want)
		}
	}
	if got := facts.returns[stableFunctionIdentity(open)][other]; got != configured {
		t.Fatalf("model relation replaced another pair: %#v", got)
	}
	// A contract a later effect layer binds still wins over the model.
	set, err := contracts.ParseFiles(
		[]contracts.File{
			{
				Path: "contracts.toml",
				Bytes: []byte(
					"version = 1\n[[functions]]\nsymbol = \"os.Open\"\n" +
						"nil-error = [{ value = 0, error = 1, when-error-nil = \"non-nil\" }]\n",
				),
			},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	resolved, err := contracts.Resolve(set, []*types.Package{open.Pkg()})
	if err != nil {
		t.Fatal(err)
	}
	facts.addContracts(resolved)
	want := rules.ReturnStateSummary{WhenErrorNil: rules.NilStateNonNil}
	if got := facts.ReturnState(open, 0, 1); got != want {
		t.Fatalf("ReturnState(os.Open) after a later contract = %#v, want %#v", got, want)
	}
}

func TestModeledReturnStatesChangeTheEffectDigest(t *testing.T) {
	t.Parallel()

	key := returnStateKey{value: 0, error: 1}
	source := newNativeEffectFacts()
	source.returns["function"] = map[returnStateKey]rules.ReturnStateSummary{
		key: {WhenErrorNil: rules.NilStateNonNil},
	}
	modeled := newNativeEffectFacts()
	modeled.returns["function"] = map[returnStateKey]rules.ReturnStateSummary{
		key: {WhenErrorNil: rules.NilStateNonNil, Modeled: true},
	}
	if source.digest() == modeled.digest() {
		t.Fatal("effect fact digest ignored whether a return state is modeled")
	}
}
