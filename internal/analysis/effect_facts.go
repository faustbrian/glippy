package analysis

import (
	"github.com/faustbrian/glippy/internal/nilability/models"
	"github.com/faustbrian/glippy/internal/nilability"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"go/token"
	"go/types"
	"maps"
	"slices"
	"sort"
	"sync"
	"strings"

	"github.com/faustbrian/glippy/internal/cache"
	"github.com/faustbrian/glippy/internal/contracts"
	"github.com/faustbrian/glippy/internal/rules"
	"golang.org/x/tools/go/packages"
)

const nativeEffectFactSchemaVersion = 80

type returnStateKey struct {
	value int
	error int
}

type returnAliasKey struct {
	result int
	argument int
}

// nativeEffectFacts contains conservative, versioned semantic summaries whose
// stable identities survive independent package loads.
type nativeEffectFacts struct {
	noReturns map[string]struct{}
	testingSkips map[string]struct{}
	testingFailures map[string]struct{}
	// processExits holds the functions whose every path ends the process.
	processExits map[string]struct{}
	parameters map[string]map[int]rules.ParameterEffectSummary
	receivers map[string]rules.ParameterEffectSummary
	writerBorrows map[string]map[int]struct{}
	noOpCloses map[string]struct{}
	returns map[string]map[returnStateKey]rules.ReturnStateSummary
	results map[string]map[int]rules.NilState
	mustUse map[string]map[int]struct{}
	blocking map[string]struct{}
	aliases map[string]map[returnAliasKey]struct{}
	cleanupManaged map[string]map[int]struct{}
	// receiverCopies holds the method results that return the address of
	// a copy of the receiver sharing every resource it holds.
	receiverCopies map[string]map[int]struct{}
	httpResponses map[string]map[int]struct{}
	httpBodies map[string]map[int]rules.HTTPBodyEffect
	// execCommands holds the functions that always return a new
	// *exec.Cmd.
	execCommands map[string]struct{}
	// staleExecCommands holds the functions a layer showed not to return
	// a new command. Neither the digest nor execCommands carries them.
	staleExecCommands map[string]struct{}
	// recoverers holds the functions that call the built-in recover
	// directly, recovererFactories those that may return such a function,
	// and certainRecovererFactories those whose every return gives one.
	recoverers map[string]struct{}
	recovererFactories map[string]struct{}
	certainRecovererFactories map[string]struct{}
	pure map[string]struct{}
	typedness map[string]rules.TypednessSummary
	// nilability holds nilability facts by package path and objectpath,
	// and nilabilityPaths the package paths that have any.
	nilability map[string]nilability.FunctionNilability
	nilabilityPaths map[string]bool
	// globalStates holds, by package path and objectpath, the state each
	// exported package variable has after its package's initialization,
	// NonNil or MayNil, or Unknown where variants solved it differently.
	globalStates map[string]nilability.State
	// foreignWrittenGlobals holds, by the same identities, the exported
	// package variables a loaded package other than their own stores into
	// or takes the address of, as main setting a library's default; their
	// recorded state does not apply (DEVELOP-7150).
	foreignWrittenGlobals map[string]bool
	// rootGlobalWrites lists, sorted, the identities of other packages'
	// variables that the roots wrote when the summaries were solved, so a
	// session can tell when a root's edit changes them (DEVELOP-7387).
	rootGlobalWrites []string
	// contracts and models are the declarations that take precedence over
	// inferred nilability summaries.
	contracts contracts.Resolved
	models models.Resolved
	// testVariants maps the types of each test variant, external test
	// package and package recompiled for a test to the package it tests.
	// Their facts are kept under their own identities, so what a reader
	// sees depends only on the variant it imports, never on which
	// variants the run loads or the order they are solved in.
	testVariants map[*types.Package]string
	// buildVariants classifies the functions defined in build-variant or
	// cgo files, for nilability.
	buildVariants map[*types.Func]buildVariantUse
	// buildVariantFiles marks the build-variant and cgo files.
	buildVariantFiles map[*token.File]bool
	// nilabilityIdentities memoizes fact identities for lookups.
	nilabilityMutex sync.Mutex
	nilabilityIdentities map[*types.Func]string
	nilabilityDeclared map[*types.Func]declaredEntry
	// layers identifies the packages loaded for the effect layers.
	layers cache.Digest
	// layerNilability holds the IDs of the packages whose nilability the
	// effect layers solved; the rule tier solves and exports the others.
	layerNilability map[string]bool
	// nilabilityPrograms counts the SSA programs built to solve these facts'
	// nilability. It describes how they were solved, not what they say, so
	// neither the digest nor a clone carries it.
	nilabilityPrograms int
	// perTarget marks facts of one target of a configured matrix, whose
	// runs are tagged with the target, so build-variant facts hold for
	// every caller and are not withheld (ADR 0017).
	perTarget bool
}

func newNativeEffectFacts() *nativeEffectFacts {
	return &nativeEffectFacts{
		noReturns: make(map[string]struct{}),
		testingSkips: make(map[string]struct{}),
		testingFailures: make(map[string]struct{}),
		processExits: make(map[string]struct{}),
		parameters: make(map[string]map[int]rules.ParameterEffectSummary),
		receivers: make(map[string]rules.ParameterEffectSummary),
		writerBorrows: make(map[string]map[int]struct{}),
		noOpCloses: make(map[string]struct{}),
		returns: make(map[string]map[returnStateKey]rules.ReturnStateSummary),
		results: make(map[string]map[int]rules.NilState),
		mustUse: make(map[string]map[int]struct{}),
		blocking: make(map[string]struct{}),
		aliases: make(map[string]map[returnAliasKey]struct{}),
		cleanupManaged: make(map[string]map[int]struct{}),
		receiverCopies: make(map[string]map[int]struct{}),
		httpResponses: make(map[string]map[int]struct{}),
		httpBodies: make(map[string]map[int]rules.HTTPBodyEffect),
		execCommands: make(map[string]struct{}),
		staleExecCommands: make(map[string]struct{}),
		recoverers: make(map[string]struct{}),
		recovererFactories: make(map[string]struct{}),
		certainRecovererFactories: make(map[string]struct{}),
		pure: make(map[string]struct{}),
		typedness: make(map[string]rules.TypednessSummary),
		nilability: make(map[string]nilability.FunctionNilability),
		nilabilityPaths: make(map[string]bool),
		globalStates: make(map[string]nilability.State),
		foreignWrittenGlobals: make(map[string]bool),
		nilabilityIdentities: make(map[*types.Func]string),
		testVariants: make(map[*types.Package]string),
		buildVariants: make(map[*types.Func]buildVariantUse),
		buildVariantFiles: make(map[*token.File]bool),
		nilabilityDeclared: make(map[*types.Func]declaredEntry),
	}
}

func cloneNativeEffectFacts(facts *nativeEffectFacts) *nativeEffectFacts {
	result := newNativeEffectFacts()
	if facts == nil {
		return result
	}
	// Read only after loading, so the clone shares it.
	result.layerNilability = facts.layerNilability
	result.perTarget = facts.perTarget
	for identity := range facts.noReturns {
		result.noReturns[identity] = struct{}{}
	}
	for identity := range facts.testingSkips {
		result.testingSkips[identity] = struct{}{}
	}
	for identity := range facts.testingFailures {
		result.testingFailures[identity] = struct{}{}
	}
	for identity := range facts.processExits {
		result.processExits[identity] = struct{}{}
	}
	for identity, parameters := range facts.parameters {
		cloned := make(map[int]rules.ParameterEffectSummary, len(parameters))
		for index, summary := range parameters {
			cloned[index] = summary
		}
		result.parameters[identity] = cloned
	}
	for identity, summary := range facts.receivers {
		result.receivers[identity] = summary
	}
	for identity, parameters := range facts.writerBorrows {
		cloned := make(map[int]struct{}, len(parameters))
		for index := range parameters {
			cloned[index] = struct{}{}
		}
		result.writerBorrows[identity] = cloned
	}
	for identity := range facts.noOpCloses {
		result.noOpCloses[identity] = struct{}{}
	}
	for identity, summaries := range facts.returns {
		cloned := make(map[returnStateKey]rules.ReturnStateSummary, len(summaries))
		for key, summary := range summaries {
			cloned[key] = summary
		}
		result.returns[identity] = cloned
	}
	for identity, states := range facts.results {
		cloned := make(map[int]rules.NilState, len(states))
		for index, state := range states {
			cloned[index] = state
		}
		result.results[identity] = cloned
	}
	for identity, indexes := range facts.mustUse {
		cloned := make(map[int]struct{}, len(indexes))
		for index := range indexes {
			cloned[index] = struct{}{}
		}
		result.mustUse[identity] = cloned
	}
	for identity := range facts.blocking {
		result.blocking[identity] = struct{}{}
	}
	for identity, aliases := range facts.aliases {
		cloned := make(map[returnAliasKey]struct{}, len(aliases))
		for key := range aliases {
			cloned[key] = struct{}{}
		}
		result.aliases[identity] = cloned
	}
	result.cleanupManaged = cloneResultIndexes(facts.cleanupManaged)
	result.receiverCopies = cloneResultIndexes(facts.receiverCopies)
	for identity, indexes := range facts.httpResponses {
		cloned := make(map[int]struct{}, len(indexes))
		for index := range indexes {
			cloned[index] = struct{}{}
		}
		result.httpResponses[identity] = cloned
	}
	for identity, indexes := range facts.httpBodies {
		result.httpBodies[identity] = maps.Clone(indexes)
	}
	maps.Copy(result.execCommands, facts.execCommands)
	maps.Copy(result.staleExecCommands, facts.staleExecCommands)
	maps.Copy(result.recoverers, facts.recoverers)
	maps.Copy(result.recovererFactories, facts.recovererFactories)
	maps.Copy(result.certainRecovererFactories, facts.certainRecovererFactories)
	for identity := range facts.pure {
		result.pure[identity] = struct{}{}
	}
	for identity, summary := range facts.typedness {
		summary.Results = slices.Clone(summary.Results)
		result.typedness[identity] = summary
	}
	for identity, fact := range facts.nilability {
		result.nilability[identity] = cloneNilabilityFact(fact)
	}
	for path := range facts.nilabilityPaths {
		result.nilabilityPaths[path] = true
	}
	for identity, state := range facts.globalStates {
		result.globalStates[identity] = state
	}
	for identity := range facts.foreignWrittenGlobals {
		result.foreignWrittenGlobals[identity] = true
	}
	result.rootGlobalWrites = slices.Clone(facts.rootGlobalWrites)
	for types_, forTest := range facts.testVariants {
		result.testVariants[types_] = forTest
	}
	maps.Copy(result.buildVariants, facts.buildVariants)
	maps.Copy(result.buildVariantFiles, facts.buildVariantFiles)
	result.contracts = facts.contracts
	result.models = facts.models
	return result
}

// ReturnState implements rules.EffectFacts across independent package loads.
func (f *nativeEffectFacts) ReturnState(
	function *types.Func,
	valueResult int,
	errorResult int,
) rules.ReturnStateSummary {
	if valueResult < 0 || errorResult < 0 {
		return rules.ReturnStateSummary{}
	}
	summary, _ := f.recordedReturnState(function, valueResult, errorResult)
	return summary
}

// recordedReturnState reports the relation the facts hold for one value
// and error result pair of function, and whether they hold one.
func (f *nativeEffectFacts) recordedReturnState(
	function *types.Func,
	valueResult int,
	errorResult int,
) (rules.ReturnStateSummary, bool) {
	if f == nil {
		return rules.ReturnStateSummary{}, false
	}
	summary, recorded := f.returns[stableFunctionIdentity(
		function,
	)][returnStateKey{value: valueResult, error: errorResult}]
	return summary, recorded
}

// ResultState implements rules.EffectFacts across independent package loads.
func (f *nativeEffectFacts) ResultState(function *types.Func, result int) rules.NilState {
	if function == nil || result < 0 {
		return rules.NilStateUnknown
	}
	if state := authoritativeResultState(function, result); state != rules.NilStateUnknown {
		return state
	}
	if f == nil {
		return rules.NilStateUnknown
	}
	return f.results[stableFunctionIdentity(function)][result]
}

func authoritativeResultState(function *types.Func, result int) rules.NilState {
	if function == nil || function.Pkg() == nil || function.Name() != "Write" || result != 1 {
		return rules.NilStateUnknown
	}
	signature, _ := types.Unalias(function.Type()).(*types.Signature)
	if signature == nil ||
		signature.Recv() == nil ||
		signature.Params() == nil ||
		signature.Params().Len() != 1 ||
		signature.Results() == nil ||
		signature.Results().Len() != 2 ||
		!types.Identical(
			signature.Params().At(0).Type(),
			types.NewSlice(types.Typ[types.Byte]),
		) ||
		!types.Identical(signature.Results().At(0).Type(), types.Typ[types.Int]) ||
		!types.Identical(
			signature.Results().At(1).Type(),
			types.Universe.Lookup("error").Type(),
		) {
		return rules.NilStateUnknown
	}
	receiver := types.Unalias(signature.Recv().Type())
	if pointer, ok := receiver.(*types.Pointer); ok {
		receiver = types.Unalias(pointer.Elem())
	}
	named, _ := receiver.(*types.Named)
	if named == nil || named.Obj() == nil || named.Obj().Pkg() == nil {
		return rules.NilStateUnknown
	}
	switch named.Obj().Pkg().Path() {
	case "bytes":
		if named.Obj().Name() == "Buffer" {
			return rules.NilStateNil
		}
	case "strings":
		if named.Obj().Name() == "Builder" {
			return rules.NilStateNil
		}
	}
	return rules.NilStateUnknown
}

func (f *nativeEffectFacts) noReturn(function *types.Func) bool {
	if f == nil {
		return false
	}
	_, found := f.noReturns[stableFunctionIdentity(function)]
	return found
}

func (f *nativeEffectFacts) testingSkip(function *types.Func) bool {
	if f == nil {
		return false
	}
	_, found := f.testingSkips[stableFunctionIdentity(function)]
	return found
}

func (f *nativeEffectFacts) testingFailure(function *types.Func) bool {
	if f == nil {
		return false
	}
	_, found := f.testingFailures[stableFunctionIdentity(function)]
	return found
}

func (f *nativeEffectFacts) processExit(function *types.Func) bool {
	if f == nil {
		return false
	}
	_, found := f.processExits[stableFunctionIdentity(function)]
	return found
}

// ParameterEffect implements rules.EffectFacts using a stable identity that
// survives the independent dependency and root package loads.
func (f *nativeEffectFacts) ParameterEffect(
	function *types.Func,
	index int,
) rules.ParameterEffectSummary {
	if f == nil || index < 0 {
		return rules.ParameterEffectSummary{}
	}
	parameters := f.parameters[stableFunctionIdentity(function)]
	return parameters[index]
}

// ReceiverEffect implements rules.EffectFacts using the same stable method
// identity across independent package loads. A standard library method in
// standardLibraryReceiverClosers closes its receiver, as its documented
// contract says, since its body is never summarized.
func (f *nativeEffectFacts) ReceiverEffect(function *types.Func) rules.ParameterEffectSummary {
	if function == nil {
		return rules.ParameterEffectSummary{}
	}
	if standardLibraryReceiverCloses(function) {
		return rules.ParameterEffectSummary{
			Known: true,
			Always: true,
			Kinds: rules.ParameterEffectClose,
			GuaranteedKinds: rules.ParameterEffectClose,
		}
	}
	if f == nil {
		return rules.ParameterEffectSummary{}
	}
	return f.receivers[stableFunctionIdentity(function)]
}

// standardLibraryReceiverClosers holds the standard library methods, keyed
// by exact full name, whose documented contract ends the receiver as Close
// does (DEVELOP-7519). The net/http documentation says Close "immediately
// closes all active net.Listeners and any connections in state StateNew,
// StateActive, or StateIdle", and Shutdown "gracefully shuts down the
// server without interrupting any active connections" by "first closing
// all open listeners, then closing all idle connections"; ListenAndServe
// says "After Server.Shutdown or Server.Close, the returned error is
// ErrServerClosed". No other exported standard library Shutdown method
// exists.
var standardLibraryReceiverClosers = map[string]struct{}{
	"(*net/http.Server).Close": {},
	"(*net/http.Server).Shutdown": {},
}

// standardLibraryReceiverCloses reports whether function is one of
// standardLibraryReceiverClosers. It checks the method name and package
// path first, so other methods never build their full name.
func standardLibraryReceiverCloses(function *types.Func) bool {
	if function.Name() != "Shutdown" && function.Name() != "Close" ||
		function.Pkg() == nil ||
		function.Pkg().Path() != "net/http" {
		return false
	}
	_, closes := standardLibraryReceiverClosers[function.Origin().FullName()]
	return closes
}

// WriterBorrow implements rules.EffectFacts across independent package loads.
func (f *nativeEffectFacts) WriterBorrow(function *types.Func, index int) bool {
	if f == nil || function == nil || index < 0 {
		return false
	}
	_, found := f.writerBorrows[stableFunctionIdentity(function)][index]
	return found
}

// NoOpClose implements rules.EffectFacts across independent package loads.
func (f *nativeEffectFacts) NoOpClose(function *types.Func) bool {
	if f == nil || function == nil {
		return false
	}
	_, found := f.noOpCloses[stableFunctionIdentity(function)]
	return found
}

// MustUseResult implements rules.EffectFacts.
func (f *nativeEffectFacts) MustUseResult(function *types.Func, index int) bool {
	if f == nil || function == nil || index < 0 {
		return false
	}
	_, found := f.mustUse[stableFunctionIdentity(function)][index]
	return found
}

// Blocking implements rules.EffectFacts.
func (f *nativeEffectFacts) Blocking(function *types.Func) bool {
	if f == nil || function == nil {
		return false
	}
	_, found := f.blocking[stableFunctionIdentity(function)]
	return found
}

// ReturnAliasesArgument implements rules.EffectFacts.
func (f *nativeEffectFacts) ReturnAliasesArgument(
	function *types.Func,
	result int,
	argument int,
) bool {
	if f == nil || function == nil || result < 0 || argument < 0 {
		return false
	}
	_, found := f.aliases[stableFunctionIdentity(
		function,
	)][returnAliasKey{result: result, argument: argument}]
	return found
}

// ReceiverCopyResult implements rules.EffectFacts.
func (f *nativeEffectFacts) ReceiverCopyResult(function *types.Func, result int) bool {
	if f == nil || function == nil || result < 0 {
		return false
	}
	_, found := f.receiverCopies[stableFunctionIdentity(function)][result]
	return found
}

// CleanupManagedResult implements rules.EffectFacts.
func (f *nativeEffectFacts) CleanupManagedResult(function *types.Func, result int) bool {
	if f == nil || function == nil || result < 0 {
		return false
	}
	_, found := f.cleanupManaged[stableFunctionIdentity(function)][result]
	return found
}

// OwnedHTTPResponseResult implements rules.EffectFacts.
func (f *nativeEffectFacts) OwnedHTTPResponseResult(function *types.Func, result int) bool {
	if f == nil || function == nil || result < 0 {
		return false
	}
	_, found := f.httpResponses[stableFunctionIdentity(function.Origin())][result]
	return found
}

// HTTPBodyEffect implements rules.EffectFacts.
func (f *nativeEffectFacts) HTTPBodyEffect(function *types.Func, index int) rules.HTTPBodyEffect {
	return f.httpBodies[stableFunctionIdentity(function.Origin())][index]
}

// addHTTPBodies exports known body effects, keeping one only when every
// package variant of its function agrees.
func (f *nativeEffectFacts) addHTTPBodies(analysis *httpBodyAnalysis) {
	aggregated := make(map[string]map[int]rules.HTTPBodyEffect)
	for function, definition := range analysis.definitions {
		identity := stableFunctionIdentity(function)
		if existing, seen := aggregated[identity]; seen {
			maps.DeleteFunc(
				existing,
				func(index int, effect rules.HTTPBodyEffect) bool {
					return definition.summaries[index] != effect
				},
			)
			continue
		}
		aggregated[identity] = maps.Clone(definition.summaries)
		maps.DeleteFunc(
			aggregated[identity],
			func(_ int, effect rules.HTTPBodyEffect) bool {
				return effect == rules.HTTPBodyUnknown
			},
		)
	}
	for identity, effects := range aggregated {
		f.httpBodies[identity] = effects
	}
}

// Pure implements rules.EffectFacts. A function is pure when its own analysis
// or the curated standard-library table proves it has no side effects;
// anything else, including functions outside the selected modules, is impure.
func (f *nativeEffectFacts) Pure(function *types.Func) bool {
	if function == nil {
		return false
	}
	function = function.Origin()
	if pureStandardLibraryFunction(function) {
		return true
	}
	if f == nil {
		return false
	}
	_, found := f.pure[stableFunctionIdentity(function)]
	return found
}

// Typedness implements rules.EffectFacts. A summary exists when the
// function's own SSA analysis or the curated standard-library table proves
// something about one of its pointer-like results.
func (f *nativeEffectFacts) Typedness(function *types.Func) (rules.TypednessSummary, bool) {
	if function == nil {
		return rules.TypednessSummary{}, false
	}
	function = function.Origin()
	if summary, found := standardLibraryTypedness(function); found {
		return summary, true
	}
	if f == nil {
		return rules.TypednessSummary{}, false
	}
	summary, found := f.typedness[stableFunctionIdentity(function)]
	return summary, found
}

// addModelNoReturns records the functions a library model marks as never
// returning, unless a project contract declares that the function returns,
// so every SSA rule's no-return predicate honors them, with or without
// nilability facts (DEVELOP-7069).
func (f *nativeEffectFacts) addModelNoReturns(
	modelSet models.Resolved,
	contractSet contracts.Resolved,
) {
	for _, function := range modelSet.NoReturnFunctions() {
		if contract, found := contractSet.Lookup(function.Origin());
			found && contract.Returns {
			continue
		}
		if identity := stableFunctionIdentity(function); identity != "" {
			f.noReturns[identity] = struct{}{}
		}
	}
}

// addModelReturnStates records the nil-error relations that standard
// library models give a value and an error result, so ReturnState answers
// for standard callees as for a configured nil_error contract, which wins
// for the pair it names. A relation whose guard is a bool, as for a
// comma-ok method, relates no error and is left out (DEVELOP-7501).
func (f *nativeEffectFacts) addModelReturnStates(modelSet models.Resolved) {
	errorType := types.Universe.Lookup("error").Type()
	for _, function := range modelSet.StandardNilErrorFunctions() {
		identity := stableFunctionIdentity(function)
		model, _ := modelSet.Function(function)
		results := function.Signature().Results()
		for _, relation := range model.NilError {
			if !types.Identical(results.At(relation.Error).Type(), errorType) {
				continue
			}
			key := returnStateKey{value: relation.Value, error: relation.Error}
			if _, configured := f.returns[identity][key]; configured {
				continue
			}
			if f.returns[identity] == nil {
				f.returns[identity] = make(
					map[returnStateKey]rules.ReturnStateSummary,
				)
			}
			f.returns[identity][key] = rules.ReturnStateSummary{
				WhenErrorNil: contractNilState(relation.WhenErrorNil),
				WhenErrorNonNil: contractNilState(relation.WhenErrorNonNil),
				Modeled: true,
			}
		}
	}
}

func (f *nativeEffectFacts) addContracts(resolved contracts.Resolved) {
	if f == nil {
		return
	}
	for _, binding := range resolved.Bindings() {
		identity := stableFunctionIdentity(binding.Function)
		if identity == "" {
			continue
		}
		contract := binding.Contract
		if contract.NoReturn {
			f.noReturns[identity] = struct{}{}
		}
		if contract.Blocking {
			f.blocking[identity] = struct{}{}
		}
		if len(contract.MustUse) != 0 {
			indexes := make(map[int]struct{}, len(contract.MustUse))
			for _, index := range contract.MustUse {
				indexes[index] = struct{}{}
			}
			f.mustUse[identity] = indexes
		}
		parameters := make(map[int]rules.ParameterEffectSummary)
		addParameterKinds := func(indices []int, kind rules.ParameterEffectKind) {
			for _, index := range indices {
				summary := parameters[index]
				summary.Known = true
				summary.Always = true
				terminal := rules.ParameterEffectClose |
					rules.ParameterEffectTransactionComplete |
					rules.ParameterEffectCancelInvoke |
					rules.ParameterEffectRelease
				if kind == rules.ParameterEffectTransfer &&
					summary.GuaranteedKinds & terminal != 0 {
					parameters[index] = summary
					continue
				}
				if kind & terminal != 0 {
					summary.Kinds &^= rules.ParameterEffectTransfer
					summary.GuaranteedKinds &^= rules.ParameterEffectTransfer
				}
				summary.Kinds |= kind
				summary.GuaranteedKinds |= kind
				parameters[index] = summary
			}
		}
		addParameterKinds(contract.Closes, rules.ParameterEffectClose)
		addParameterKinds(contract.TakesOwnership, rules.ParameterEffectTransfer)
		addParameterKinds(
			contract.CompletesTransaction,
			rules.ParameterEffectTransactionComplete,
		)
		addParameterKinds(contract.InvokesCancellation, rules.ParameterEffectCancelInvoke)
		if len(parameters) != 0 {
			f.parameters[identity] = parameters
		}
		if len(contract.NilError) != 0 {
			states := make(
				map[returnStateKey]rules.ReturnStateSummary,
				len(contract.NilError),
			)
			for _, relation := range contract.NilError {
				states[returnStateKey{
					value: relation.Value,
					error: relation.Error,
				}] = rules.ReturnStateSummary{
						WhenErrorNil: contractNilState(
							relation.WhenErrorNil,
						),
						WhenErrorNonNil: contractNilState(
							relation.WhenErrorNonNil,
						),
					}
			}
			f.returns[identity] = states
		}
		if len(contract.ReturnsAlias) != 0 {
			aliases := make(map[returnAliasKey]struct{}, len(contract.ReturnsAlias))
			for _, relation := range contract.ReturnsAlias {
				aliases[returnAliasKey{
					result: relation.Result,
					argument: relation.Argument,
				}] = struct{}{}
			}
			f.aliases[identity] = aliases
		}
	}
}

func contractNilState(state contracts.NilState) rules.NilState {
	switch state {
	case contracts.NilStateNil:
		return rules.NilStateNil
	case contracts.NilStateNonNil:
		return rules.NilStateNonNil
	default:
		return rules.NilStateUnknown
	}
}

func (f *nativeEffectFacts) addNoReturns(analysis *noReturnAnalysis) {
	if f == nil || analysis == nil {
		return
	}
	analysis.resolve()
	testingSkips := make(map[string]bool)
	testingFailures := make(map[string]bool)
	processExits := make(map[string]bool)
	for function, definition := range analysis.definitions {
		identity := stableFunctionIdentity(function)
		if identity == "" || definition == nil || definition.variant {
			continue
		}
		if definition.noReturn {
			f.noReturns[identity] = struct{}{}
		}
		candidate := definition != nil && definition.noReturn && definition.testingSkip
		if existing, found := testingSkips[identity]; found {
			testingSkips[identity] = existing && candidate
		} else {
			testingSkips[identity] = candidate
		}
		failureCandidate := definition != nil &&
			definition.noReturn &&
			definition.testingFailure
		if existing, found := testingFailures[identity]; found {
			testingFailures[identity] = existing && failureCandidate
		} else {
			testingFailures[identity] = failureCandidate
		}
		exitCandidate := definition.noReturn && definition.processExit
		if existing, found := processExits[identity]; found {
			processExits[identity] = existing && exitCandidate
		} else {
			processExits[identity] = exitCandidate
		}
	}
	for identity, testingSkip := range testingSkips {
		if testingSkip {
			f.testingSkips[identity] = struct{}{}
		} else {
			delete(f.testingSkips, identity)
		}
	}
	for identity, testingFailure := range testingFailures {
		if testingFailure {
			f.testingFailures[identity] = struct{}{}
		} else {
			delete(f.testingFailures, identity)
		}
	}
	for identity, processExit := range processExits {
		if processExit {
			f.processExits[identity] = struct{}{}
		} else {
			delete(f.processExits, identity)
		}
	}
}

func (f *nativeEffectFacts) addParameterEffects(analysis *parameterEffectAnalysis) {
	if f == nil || analysis == nil {
		return
	}
	for function, definition := range analysis.definitions {
		identity := stableFunctionIdentity(function)
		if identity == "" || definition == nil || definition.variant {
			continue
		}
		parameters := make(map[int]rules.ParameterEffectSummary)
		for index, summary := range definition.summaries {
			if summary.Known {
				parameters[index] = summary
			}
		}
		if len(parameters) != 0 {
			existing := f.parameters[identity]
			if existing == nil {
				existing = make(map[int]rules.ParameterEffectSummary)
				f.parameters[identity] = existing
			}
			for index, summary := range parameters {
				if _, configured := existing[index]; !configured {
					existing[index] = summary
				}
			}
		}
	}
	type receiverAggregate struct {
		summary rules.ParameterEffectSummary
		valid bool
	}
	receivers := make(map[string]receiverAggregate)
	for function, definition := range analysis.definitions {
		if definition == nil ||
			definition.variant ||
			definition.signature == nil ||
			definition.signature.Recv() == nil {
			continue
		}
		identity := stableFunctionIdentity(function)
		if identity == "" {
			continue
		}
		summary := definition.receiver
		candidate := receiverAggregate{
			summary: summary,
			valid: definition.receiverBuilt && summary.Known,
		}
		if existing, found := receivers[identity]; found {
			candidate.valid = existing.valid &&
				candidate.valid &&
				existing.summary == candidate.summary
			candidate.summary = existing.summary
		}
		receivers[identity] = candidate
	}
	for identity, candidate := range receivers {
		if !candidate.valid {
			delete(f.receivers, identity)
			continue
		}
		if _, configured := f.receivers[identity]; !configured {
			f.receivers[identity] = candidate.summary
		}
	}
	noOpCloses := make(map[string]bool)
	seenNoOpClose := make(map[string]struct{})
	for function, definition := range analysis.definitions {
		if definition == nil || !definition.closeMethod {
			continue
		}
		identity := stableFunctionIdentity(function)
		if identity == "" {
			continue
		}
		if _, seen := seenNoOpClose[identity]; !seen {
			seenNoOpClose[identity] = struct{}{}
			noOpCloses[identity] = definition.noOpClose
			continue
		}
		noOpCloses[identity] = noOpCloses[identity] && definition.noOpClose
	}
	for identity, noOp := range noOpCloses {
		if !noOp {
			delete(f.noOpCloses, identity)
			continue
		}
		f.noOpCloses[identity] = struct{}{}
	}
}

func (f *nativeEffectFacts) addWriterBorrows(analysis *writerBorrowAnalysis) {
	if f == nil || analysis == nil {
		return
	}
	aggregated := make(map[string]map[int]struct{})
	seen := make(map[string]struct{})
	for _, definition := range analysis.ordered {
		if definition == nil || definition.function == nil {
			continue
		}
		identity := stableFunctionIdentity(definition.function)
		if identity == "" {
			continue
		}
		candidate := make(map[int]struct{})
		for index, borrows := range analysis.borrows[definition.function] {
			if borrows {
				candidate[index] = struct{}{}
			}
		}
		if _, found := seen[identity]; !found {
			seen[identity] = struct{}{}
			aggregated[identity] = candidate
			continue
		}
		for index := range aggregated[identity] {
			if _, found := candidate[index]; !found {
				delete(aggregated[identity], index)
			}
		}
	}
	for identity, parameters := range aggregated {
		if existing, found := f.writerBorrows[identity]; found {
			for index := range existing {
				if _, agreed := parameters[index]; !agreed {
					delete(existing, index)
				}
			}
			if len(existing) == 0 {
				delete(f.writerBorrows, identity)
			}
			continue
		}
		if len(parameters) != 0 {
			f.writerBorrows[identity] = parameters
		}
	}
}

func (f *nativeEffectFacts) addReturnStates(analysis *returnStateAnalysis) {
	if f == nil || analysis == nil {
		return
	}
	for function, summaries := range analysis.summaries {
		identity := stableFunctionIdentity(function)
		if identity == "" || len(summaries) == 0 {
			continue
		}
		cloned := make(map[returnStateKey]rules.ReturnStateSummary, len(summaries))
		for key, summary := range summaries {
			cloned[key] = summary
		}
		existing := f.returns[identity]
		if existing == nil {
			existing = make(map[returnStateKey]rules.ReturnStateSummary)
			f.returns[identity] = existing
		}
		for key, summary := range cloned {
			if _, configured := existing[key]; !configured {
				existing[key] = summary
			}
		}
	}
}

func (f *nativeEffectFacts) addResultStates(analysis *returnStateAnalysis) {
	if f == nil || analysis == nil {
		return
	}
	aggregated := make(map[string]map[int]rules.NilState)
	seen := make(map[string]struct{})
	for _, definition := range analysis.definitions {
		identity := stableFunctionIdentity(definition.function)
		if identity == "" {
			continue
		}
		states := analysis.resultStates[definition.function]
		if _, found := seen[identity]; !found {
			seen[identity] = struct{}{}
			cloned := make(map[int]rules.NilState, len(states))
			for index, state := range states {
				cloned[index] = state
			}
			aggregated[identity] = cloned
			continue
		}
		for index, state := range aggregated[identity] {
			if candidate, found := states[index]; !found || candidate != state {
				delete(aggregated[identity], index)
			}
		}
	}
	for identity, states := range aggregated {
		if len(states) == 0 {
			delete(f.results, identity)
			continue
		}
		existing := f.results[identity]
		if existing == nil {
			f.results[identity] = states
			continue
		}
		for index, state := range existing {
			if candidate, found := states[index]; !found || candidate != state {
				delete(existing, index)
			}
		}
		if len(existing) == 0 {
			delete(f.results, identity)
		}
	}
}

func (f *nativeEffectFacts) addCleanupManagedResults(analysis *managedResultAnalysis) {
	if f == nil || analysis == nil {
		return
	}
	replaceResultIndexes(
		f.cleanupManaged,
		agreeingResultIndexes(analysis.definitions, analysis.summaries),
	)
	replaceResultIndexes(
		f.receiverCopies,
		agreeingResultIndexes(analysis.definitions, analysis.receiverCopies),
	)
}

// agreeingResultIndexes keeps, for each stable function identity, the result
// indexes that every package variant of the function records.
func agreeingResultIndexes(
	definitions []managedResultDefinition,
	summaries map[*types.Func]map[int]struct{},
) map[string]map[int]struct{} {
	aggregated := make(map[string]map[int]struct{})
	for _, definition := range definitions {
		identity := stableFunctionIdentity(definition.function)
		if identity == "" {
			continue
		}
		indexes := summaries[definition.function]
		if _, found := aggregated[identity]; !found {
			aggregated[identity] = make(map[int]struct{}, len(indexes))
			for index := range indexes {
				aggregated[identity][index] = struct{}{}
			}
			continue
		}
		for index := range aggregated[identity] {
			if _, recorded := indexes[index]; !recorded {
				delete(aggregated[identity], index)
			}
		}
	}
	return aggregated
}

func replaceResultIndexes(
	target map[string]map[int]struct{},
	aggregated map[string]map[int]struct{},
) {
	for identity, indexes := range aggregated {
		if len(indexes) == 0 {
			delete(target, identity)
			continue
		}
		target[identity] = indexes
	}
}

func cloneResultIndexes(source map[string]map[int]struct{}) map[string]map[int]struct{} {
	cloned := make(map[string]map[int]struct{}, len(source))
	for identity, indexes := range source {
		cloned[identity] = maps.Clone(indexes)
	}
	return cloned
}

// addHTTPResponseResults exports owned response results, keeping a result
// only when every package variant of its function proves it.
func (f *nativeEffectFacts) addHTTPResponseResults(analysis *httpResponseResultAnalysis) {
	aggregated := make(map[string]map[int]struct{})
	for _, definition := range analysis.definitions {
		identity := stableFunctionIdentity(definition.function)
		indexes := analysis.summaries[definition.function]
		existing, seen := aggregated[identity]
		if !seen {
			cloned := make(map[int]struct{}, len(indexes))
			for index := range indexes {
				cloned[index] = struct{}{}
			}
			aggregated[identity] = cloned
			continue
		}
		for index := range existing {
			if _, owned := indexes[index]; !owned {
				delete(existing, index)
			}
		}
	}
	for identity, indexes := range aggregated {
		if len(indexes) == 0 {
			delete(f.httpResponses, identity)
			continue
		}
		f.httpResponses[identity] = indexes
	}
}

// addPurity exports one wave's purity and returns the identities it found
// impure in at least one package variant.
func (f *nativeEffectFacts) addPurity(analysis *purityAnalysis) []string {
	aggregated := make(map[string]bool)
	for _, function := range analysis.functions {
		identity := stableFunctionIdentity(function.Object().(*types.Func))
		pure := analysis.results[function]
		if existing, found := aggregated[identity]; found {
			pure = existing && pure
		}
		aggregated[identity] = pure
	}
	impure := make([]string, 0)
	for identity, pure := range aggregated {
		if pure {
			f.pure[identity] = struct{}{}
		} else {
			delete(f.pure, identity)
			impure = append(impure, identity)
		}
	}
	return impure
}

// effectDigestTag opens each record of one fact set in the native effect
// digest. Every set has its own tag, so records of two sets never share
// digest bytes. The test of this file requires every tag to be a constant
// of the block below with a value no other constant has.
type effectDigestTag byte

// The values of retired tags, such as 9, 10, 11, 15, 16 and 26, are free
// only because each change bumps nativeEffectFactSchemaVersion; a new set
// takes the next value after the highest.
const (
	effectDigestTagNoReturn effectDigestTag = 0
	effectDigestTagParameter effectDigestTag = 1
	effectDigestTagReturnState effectDigestTag = 2
	effectDigestTagMustUse effectDigestTag = 3
	effectDigestTagBlocking effectDigestTag = 4
	effectDigestTagReturnAlias effectDigestTag = 5
	effectDigestTagCleanupManaged effectDigestTag = 6
	effectDigestTagReceiver effectDigestTag = 7
	effectDigestTagResultState effectDigestTag = 8
	effectDigestTagNoOpClose effectDigestTag = 12
	effectDigestTagTestingSkip effectDigestTag = 13
	effectDigestTagTestingFailure effectDigestTag = 14
	effectDigestTagWriterBorrow effectDigestTag = 17
	effectDigestTagPure effectDigestTag = 18
	effectDigestTagTypedness effectDigestTag = 19
	effectDigestTagHTTPResponse effectDigestTag = 20
	effectDigestTagHTTPBody effectDigestTag = 21
	effectDigestTagGlobalState effectDigestTag = 22
	effectDigestTagForeignWrittenGlobal effectDigestTag = 23
	effectDigestTagExecCommand effectDigestTag = 24
	effectDigestTagReceiverCopy effectDigestTag = 25
	effectDigestTagRecoverer effectDigestTag = 27
	effectDigestTagRecovererFactory effectDigestTag = 28
	effectDigestTagProcessExit effectDigestTag = 29
	effectDigestTagNilability effectDigestTag = 30
	effectDigestTagCertainRecovererFactory effectDigestTag = 31
)

// writeEffectDigestTag opens one record of the fact set tag names.
func writeEffectDigestTag(
	digest interface {
		Write([]byte) (int, error)
	},
	tag effectDigestTag,
) {
	_, _ = digest.Write([]byte{byte(tag)})
}

// writeEffectDigestFlag writes one boolean field of a record as 1 or 0.
func writeEffectDigestFlag(
	digest interface {
		Write([]byte) (int, error)
	},
	value bool,
) {
	flag := byte(0)
	if value {
		flag = 1
	}
	_, _ = digest.Write([]byte{flag})
}

func (f *nativeEffectFacts) digest() cache.Digest {
	if f == nil {
		f = newNativeEffectFacts()
	}
	digest := sha256.New()
	var version [8]byte
	binary.BigEndian.PutUint64(version[:], nativeEffectFactSchemaVersion)
	_, _ = digest.Write(version[:])
	if f.perTarget {
		_, _ = digest.Write([]byte("per-target"))
	}
	identities := make([]string, 0, len(f.noReturns))
	for identity := range f.noReturns {
		identities = append(identities, identity)
	}
	sort.Strings(identities)
	for _, identity := range identities {
		writeEffectDigestTag(digest, effectDigestTagNoReturn)
		binary.BigEndian.PutUint64(version[:], uint64(len(identity)))
		_, _ = digest.Write(version[:])
		_, _ = digest.Write([]byte(identity))
	}
	testingSkips := make([]string, 0, len(f.testingSkips))
	for identity := range f.testingSkips {
		testingSkips = append(testingSkips, identity)
	}
	sort.Strings(testingSkips)
	for _, identity := range testingSkips {
		writeEffectDigestTag(digest, effectDigestTagTestingSkip)
		writeEffectIdentity(digest, version[:], identity)
	}
	testingFailures := make([]string, 0, len(f.testingFailures))
	for identity := range f.testingFailures {
		testingFailures = append(testingFailures, identity)
	}
	sort.Strings(testingFailures)
	for _, identity := range testingFailures {
		writeEffectDigestTag(digest, effectDigestTagTestingFailure)
		writeEffectIdentity(digest, version[:], identity)
	}
	type parameterRecord struct {
		identity string
		index int
		summary rules.ParameterEffectSummary
	}
	parameters := make([]parameterRecord, 0)
	for identity, summaries := range f.parameters {
		for index, summary := range summaries {
			parameters = append(
				parameters,
				parameterRecord{identity: identity, index: index, summary: summary},
			)
		}
	}
	sort.Slice(
		parameters,
		func(first, second int) bool {
			if parameters[first].identity != parameters[second].identity {
				return parameters[first].identity < parameters[second].identity
			}
			return parameters[first].index < parameters[second].index
		},
	)
	for _, parameter := range parameters {
		writeEffectDigestTag(digest, effectDigestTagParameter)
		binary.BigEndian.PutUint64(version[:], uint64(len(parameter.identity)))
		_, _ = digest.Write(version[:])
		_, _ = digest.Write([]byte(parameter.identity))
		binary.BigEndian.PutUint64(version[:], uint64(parameter.index))
		_, _ = digest.Write(version[:])
		writeEffectDigestFlag(digest, parameter.summary.Known)
		writeEffectDigestFlag(digest, parameter.summary.Always)
		_, _ = digest.Write([]byte{byte(parameter.summary.Kinds)})
		_, _ = digest.Write([]byte{byte(parameter.summary.GuaranteedKinds)})
		writeEffectDigestFlag(digest, parameter.summary.Rebound)
		writeEffectDigestFlag(digest, parameter.summary.OnlyReadsThrough)
		writeEffectDigestFlag(digest, parameter.summary.OnlyBorrowsThrough)
	}
	type writerBorrowRecord struct {
		identity string
		index int
	}
	writerBorrows := make([]writerBorrowRecord, 0)
	for identity, parameters := range f.writerBorrows {
		for index := range parameters {
			writerBorrows = append(
				writerBorrows,
				writerBorrowRecord{identity: identity, index: index},
			)
		}
	}
	sort.Slice(
		writerBorrows,
		func(first, second int) bool {
			if writerBorrows[first].identity != writerBorrows[second].identity {
				return writerBorrows[first].identity <
					writerBorrows[second].identity
			}
			return writerBorrows[first].index < writerBorrows[second].index
		},
	)
	for _, borrow := range writerBorrows {
		writeEffectDigestTag(digest, effectDigestTagWriterBorrow)
		writeEffectIdentity(digest, version[:], borrow.identity)
		binary.BigEndian.PutUint64(version[:], uint64(borrow.index))
		_, _ = digest.Write(version[:])
	}
	type receiverRecord struct {
		identity string
		summary rules.ParameterEffectSummary
	}
	receivers := make([]receiverRecord, 0)
	for identity, summary := range f.receivers {
		receivers = append(receivers, receiverRecord{identity: identity, summary: summary})
	}
	sort.Slice(
		receivers,
		func(left, right int) bool {
			return receivers[left].identity < receivers[right].identity
		},
	)
	for _, receiver := range receivers {
		writeEffectDigestTag(digest, effectDigestTagReceiver)
		writeEffectIdentity(digest, version[:], receiver.identity)
		writeEffectDigestFlag(digest, receiver.summary.Known)
		writeEffectDigestFlag(digest, receiver.summary.Always)
		_, _ = digest.Write([]byte{byte(receiver.summary.Kinds)})
		_, _ = digest.Write([]byte{byte(receiver.summary.GuaranteedKinds)})
		writeEffectDigestFlag(digest, receiver.summary.Rebound)
	}
	noOpCloses := make([]string, 0, len(f.noOpCloses))
	for identity := range f.noOpCloses {
		noOpCloses = append(noOpCloses, identity)
	}
	sort.Strings(noOpCloses)
	for _, identity := range noOpCloses {
		writeEffectDigestTag(digest, effectDigestTagNoOpClose)
		writeEffectIdentity(digest, version[:], identity)
	}
	type returnRecord struct {
		identity string
		key returnStateKey
		summary rules.ReturnStateSummary
	}
	returns := make([]returnRecord, 0)
	for identity, summaries := range f.returns {
		for key, summary := range summaries {
			returns = append(
				returns,
				returnRecord{identity: identity, key: key, summary: summary},
			)
		}
	}
	sort.Slice(
		returns,
		func(first, second int) bool {
			if returns[first].identity != returns[second].identity {
				return returns[first].identity < returns[second].identity
			}
			if returns[first].key.value != returns[second].key.value {
				return returns[first].key.value < returns[second].key.value
			}
			return returns[first].key.error < returns[second].key.error
		},
	)
	for _, returned := range returns {
		writeEffectDigestTag(digest, effectDigestTagReturnState)
		binary.BigEndian.PutUint64(version[:], uint64(len(returned.identity)))
		_, _ = digest.Write(version[:])
		_, _ = digest.Write([]byte(returned.identity))
		binary.BigEndian.PutUint64(version[:], uint64(returned.key.value))
		_, _ = digest.Write(version[:])
		binary.BigEndian.PutUint64(version[:], uint64(returned.key.error))
		_, _ = digest.Write(version[:])
		_, _ = digest.Write([]byte{byte(returned.summary.WhenErrorNil)})
		_, _ = digest.Write([]byte{byte(returned.summary.WhenErrorNonNil)})
		modeled := byte(0)
		if returned.summary.Modeled {
			modeled = 1
		}
		_, _ = digest.Write([]byte{modeled})
	}
	type resultRecord struct {
		identity string
		index int
		state rules.NilState
	}
	results := make([]resultRecord, 0)
	for identity, states := range f.results {
		for index, state := range states {
			results = append(
				results,
				resultRecord{identity: identity, index: index, state: state},
			)
		}
	}
	sort.Slice(
		results,
		func(left, right int) bool {
			if results[left].identity != results[right].identity {
				return results[left].identity < results[right].identity
			}
			return results[left].index < results[right].index
		},
	)
	for _, result := range results {
		writeEffectDigestTag(digest, effectDigestTagResultState)
		writeEffectIdentity(digest, version[:], result.identity)
		binary.BigEndian.PutUint64(version[:], uint64(result.index))
		_, _ = digest.Write(version[:])
		_, _ = digest.Write([]byte{byte(result.state)})
	}
	type indexedRecord struct {
		identity string
		index int
	}
	mustUse := make([]indexedRecord, 0)
	for identity, indexes := range f.mustUse {
		for index := range indexes {
			mustUse = append(mustUse, indexedRecord{identity: identity, index: index})
		}
	}
	sort.Slice(
		mustUse,
		func(left, right int) bool {
			if mustUse[left].identity != mustUse[right].identity {
				return mustUse[left].identity < mustUse[right].identity
			}
			return mustUse[left].index < mustUse[right].index
		},
	)
	for _, record := range mustUse {
		writeEffectDigestTag(digest, effectDigestTagMustUse)
		writeEffectIdentity(digest, version[:], record.identity)
		binary.BigEndian.PutUint64(version[:], uint64(record.index))
		_, _ = digest.Write(version[:])
	}
	blocking := make([]string, 0)
	for identity := range f.blocking {
		blocking = append(blocking, identity)
	}
	sort.Strings(blocking)
	for _, identity := range blocking {
		writeEffectDigestTag(digest, effectDigestTagBlocking)
		writeEffectIdentity(digest, version[:], identity)
	}
	type aliasRecord struct {
		identity string
		key returnAliasKey
	}
	aliases := make([]aliasRecord, 0)
	for identity, values := range f.aliases {
		for key := range values {
			aliases = append(aliases, aliasRecord{identity: identity, key: key})
		}
	}
	sort.Slice(
		aliases,
		func(left, right int) bool {
			if aliases[left].identity != aliases[right].identity {
				return aliases[left].identity < aliases[right].identity
			}
			if aliases[left].key.result != aliases[right].key.result {
				return aliases[left].key.result < aliases[right].key.result
			}
			return aliases[left].key.argument < aliases[right].key.argument
		},
	)
	for _, record := range aliases {
		writeEffectDigestTag(digest, effectDigestTagReturnAlias)
		writeEffectIdentity(digest, version[:], record.identity)
		binary.BigEndian.PutUint64(version[:], uint64(record.key.result))
		_, _ = digest.Write(version[:])
		binary.BigEndian.PutUint64(version[:], uint64(record.key.argument))
		_, _ = digest.Write(version[:])
	}
	writeResultIndexes(digest, version[:], effectDigestTagCleanupManaged, f.cleanupManaged)
	writeResultIndexes(digest, version[:], effectDigestTagReceiverCopy, f.receiverCopies)
	httpResponses := make([]indexedRecord, 0)
	for identity, indexes := range f.httpResponses {
		for index := range indexes {
			httpResponses = append(
				httpResponses,
				indexedRecord{identity: identity, index: index},
			)
		}
	}
	sort.Slice(
		httpResponses,
		func(left, right int) bool {
			if httpResponses[left].identity != httpResponses[right].identity {
				return httpResponses[left].identity < httpResponses[right].identity
			}
			return httpResponses[left].index < httpResponses[right].index
		},
	)
	for _, record := range httpResponses {
		writeEffectDigestTag(digest, effectDigestTagHTTPResponse)
		writeEffectIdentity(digest, version[:], record.identity)
		binary.BigEndian.PutUint64(version[:], uint64(record.index))
		_, _ = digest.Write(version[:])
	}
	for _, identity := range slices.Sorted(maps.Keys(f.httpBodies)) {
		for _, index := range slices.Sorted(maps.Keys(f.httpBodies[identity])) {
			writeEffectDigestTag(digest, effectDigestTagHTTPBody)
			_, _ = digest.Write([]byte{byte(f.httpBodies[identity][index])})
			writeEffectIdentity(digest, version[:], identity)
			binary.BigEndian.PutUint64(version[:], uint64(index))
			_, _ = digest.Write(version[:])
		}
	}
	for _, identity := range slices.Sorted(maps.Keys(f.execCommands)) {
		writeEffectDigestTag(digest, effectDigestTagExecCommand)
		writeEffectIdentity(digest, version[:], identity)
	}
	for _, identity := range slices.Sorted(maps.Keys(f.recoverers)) {
		writeEffectDigestTag(digest, effectDigestTagRecoverer)
		writeEffectIdentity(digest, version[:], identity)
	}
	for _, identity := range slices.Sorted(maps.Keys(f.recovererFactories)) {
		writeEffectDigestTag(digest, effectDigestTagRecovererFactory)
		writeEffectIdentity(digest, version[:], identity)
	}
	for _, identity := range slices.Sorted(maps.Keys(f.certainRecovererFactories)) {
		writeEffectDigestTag(digest, effectDigestTagCertainRecovererFactory)
		writeEffectIdentity(digest, version[:], identity)
	}
	for _, identity := range slices.Sorted(maps.Keys(f.processExits)) {
		writeEffectDigestTag(digest, effectDigestTagProcessExit)
		writeEffectIdentity(digest, version[:], identity)
	}
	pure := make([]string, 0)
	for identity := range f.pure {
		pure = append(pure, identity)
	}
	sort.Strings(pure)
	for _, identity := range pure {
		writeEffectDigestTag(digest, effectDigestTagPure)
		writeEffectIdentity(digest, version[:], identity)
	}
	typed := make([]string, 0)
	for identity := range f.typedness {
		typed = append(typed, identity)
	}
	sort.Strings(typed)
	for _, identity := range typed {
		summary := f.typedness[identity]
		writeEffectDigestTag(digest, effectDigestTagTypedness)
		writeEffectIdentity(digest, version[:], identity)
		writeEffectDigestFlag(digest, summary.Trivial)
		binary.BigEndian.PutUint64(version[:], uint64(len(summary.Results)))
		_, _ = digest.Write(version[:])
		for _, result := range summary.Results {
			_, _ = digest.Write([]byte{byte(result.Inner), byte(result.Outer)})
		}
	}
	writeNilabilityDigest(f, digest, version[:])
	var result cache.Digest
	copy(result[:], digest.Sum(nil))
	return result
}

// writeResultIndexes writes every function identity and result index of one
// fact kind in sorted order after its tag.
func writeResultIndexes(
	digest interface {
		Write([]byte) (int, error)
	},
	buffer []byte,
	tag effectDigestTag,
	facts map[string]map[int]struct{},
) {
	for _, identity := range slices.Sorted(maps.Keys(facts)) {
		for _, index := range slices.Sorted(maps.Keys(facts[identity])) {
			writeEffectDigestTag(digest, tag)
			writeEffectIdentity(digest, buffer, identity)
			binary.BigEndian.PutUint64(buffer, uint64(index))
			_, _ = digest.Write(buffer)
		}
	}
}

func writeEffectIdentity(
	digest interface {
		Write([]byte) (int, error)
	},
	scratch []byte,
	identity string,
) {
	binary.BigEndian.PutUint64(scratch, uint64(len(identity)))
	_, _ = digest.Write(scratch)
	_, _ = digest.Write([]byte(identity))
}

func stableFunctionIdentity(function *types.Func) string {
	if function == nil || function.Pkg() == nil {
		return ""
	}
	return types.ObjectString(
		function,
		func(package_ *types.Package) string {
			if package_ == nil {
				return ""
			}
			return package_.Path()
		},
	)
}

func loadNativeEffectFacts(
	ctx context.Context,
	options PackageLoadOptions,
	roots []*packages.Package,
	rootSources PackageSourceSet,
) (*nativeEffectFacts, error) {
	facts := newNativeEffectFacts()
	facts.perTarget = options.ConfiguredTarget
	resolved, err := contracts.Resolve(options.Contracts, effectTypePackages(roots))
	if err != nil {
		return nil, fmt.Errorf("resolve project semantic contracts: %w", err)
	}
	facts.addContracts(resolved)
	goVersion, err := goCommandVersion(ctx, options)
	if err != nil {
		return nil, err
	}
	modelSet, err := resolveNilabilityModelsFor(goVersion, roots)
	if err != nil {
		return nil, err
	}
	facts.addModelNoReturns(modelSet, resolved)
	facts.addModelReturnStates(modelSet)
	if options.LoadNilabilityFacts {
		facts.contracts = resolved
		facts.models = modelSet
	}
	prefixes := options.effectPrefixes
	if prefixes == nil {
		prefixes = effectModulePrefixes(roots)
	}
	// Roots outside any module, such as a file the go command builds as
	// command-line-arguments, have no local imports, but in root-layer
	// mode their own facts still come from here.
	if len(prefixes) == 0 && !options.rootEffectLayer {
		return facts, nil
	}
	seen := make(map[string]struct{})
	for _, root := range roots {
		if root != nil && root.PkgPath != "" {
			seen[root.PkgPath] = struct{}{}
		}
	}
	// The package graph lists every local package the roots import,
	// directly or not, so the layers load in one call. A later round loads
	// only what that graph left out.
	current, err := localEffectClosure(roots, prefixes, seen)
	if err != nil {
		return nil, err
	}
	layers := make([][]*packages.Package, 0)
	maximumPackages := options.MaxPackages
	if maximumPackages == 0 {
		maximumPackages = DefaultMaxPackages
	}
	maximumSourceFiles := options.MaxSourceFiles
	if maximumSourceFiles == 0 {
		maximumSourceFiles = DefaultMaxSourceFiles
	}
	maximumSourceBytes := options.MaxSourceBytes
	if maximumSourceBytes == 0 {
		maximumSourceBytes = DefaultMaxSourceBytes
	}
	loadedCount := len(roots)
	loadedSources := make(map[string]struct{})
	var loadedBytes int64
	for _, path := range rootSources.Paths() {
		file, found := rootSources.Lookup(path)
		if !found {
			return nil, fmt.Errorf("native effect root source %q is missing", path)
		}
		loadedSources[path] = struct{}{}
		loadedBytes += int64(len(file.Bytes()))
	}
	// With dependency syntax the load already type-checked every local
	// import from source, so those packages are the layers as they are.
	if options.LoadDependencySyntax && len(current) > 0 {
		if typed, ok := typedLocalImports(roots, current); ok {
			layers = append(layers, typed)
			current = localEffectImports(typed, prefixes, seen)
		}
	}
	// countLoad charges a load's packages and new sources to the budgets.
	countLoad := func(loaded PackageLoadResult) error {
		loadedCount += len(loaded.Packages)
		if loadedCount > maximumPackages {
			return fmt.Errorf(
				"native effect graph exceeds %d-package limit",
				maximumPackages,
			)
		}
		for _, path := range loaded.Sources.Paths() {
			if _, found := loadedSources[path]; found {
				continue
			}
			file, found := loaded.Sources.Lookup(path)
			if !found {
				return fmt.Errorf("native effect source %q is missing", path)
			}
			loadedSources[path] = struct{}{}
			loadedBytes += int64(len(file.Bytes()))
			if len(loadedSources) > maximumSourceFiles {
				return fmt.Errorf(
					"native effect source set exceeds %d-file limit",
					maximumSourceFiles,
				)
			}
			if loadedBytes > maximumSourceBytes {
				return fmt.Errorf(
					"native effect source set exceeds %d-byte limit",
					maximumSourceBytes,
				)
			}
		}
		return nil
	}
	for len(current) != 0 {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		layerOptions := clonePackageLoadOptions(options)
		layerOptions.Patterns = current
		layerOptions.Tests = false
		layerOptions.LoadDependencySyntax = false
		layerOptions.LoadEffectFacts = false
		layerOptions.LoadPurityFacts = false
		layerOptions.LoadNilabilityFacts = false
		loaded, err := LoadPackages(ctx, layerOptions)
		if err != nil {
			return nil, fmt.Errorf("load native effect inputs: %w", err)
		}
		if err := countLoad(loaded); err != nil {
			return nil, err
		}
		layers = append(layers, loaded.Packages)
		current = localEffectImports(loaded.Packages, prefixes, seen)
	}
	variantLoad, variants, err := loadImportedTestVariants(ctx, options, roots)
	if err != nil {
		return nil, err
	}
	if err := countLoad(variantLoad); err != nil {
		return nil, err
	}
	if err := solveNativeEffectLayers(
		ctx,
		options,
		goVersion,
		roots,
		rootSources,
		prefixes,
		layers,
		variants,
		facts,
		false,
	);
		err != nil {
		return nil, err
	}
	return facts, nil
}

// newLayerFieldOwners creates the field owner index of one layer solve.
// Tests replace it to count the scope walks.
var newLayerFieldOwners = contracts.NewFieldOwners

// solveNativeEffectLayers binds each layer's contracts and models, records
// which layers the facts came from, and solves the layers' facts in height
// order, as a cold load does; a package session's rebuild after a
// dependency edit solves its fresh packages the same way. Variants are the
// in-package test variants loadImportedTestVariants returned; they are
// solved just before the roots' test variants, which a package run solves
// with them.
func solveNativeEffectLayers(
	ctx context.Context,
	options PackageLoadOptions,
	goVersion string,
	roots []*packages.Package,
	rootSources PackageSourceSet,
	prefixes []string,
	layers [][]*packages.Package,
	variants []*packages.Package,
	facts *nativeEffectFacts,
	rootsCoverLayers bool,
) error {
	// On the session rebuild's incremental path every package is
	// type-checked from source, so the roots' and the layers' type graphs
	// agree, which the skip below relies on.
	// The roots' types reach only what their imports' export data names, so
	// a package that only an effect layer's source uses, such as a
	// third-party logger behind a local wrapper that is not inlined, is
	// bound to its contracts and models through the layer's own load.
	// Otherwise what an effect layer's functions are known to do would
	// depend on which packages are roots.
	var reached map[string]bool
	if rootsCoverLayers {
		reached = reachedPackagePaths(roots)
	}
	for _, layer := range layers {
		// A layer whose imports the roots already reach binds nothing the
		// roots' resolution did not, which a session rebuild skips.
		if rootsCoverLayers && pathsCovered(reachedPackagePaths(layer), reached) {
			continue
		}
		layerContracts, err := contracts.Resolve(
			options.Contracts,
			effectTypePackages(layer),
		)
		if err != nil {
			return fmt.Errorf("resolve project semantic contracts: %w", err)
		}
		facts.addContracts(layerContracts)
		layerModels, err := resolveNilabilityModelsFor(goVersion, layer)
		if err != nil {
			return err
		}
		facts.addModelNoReturns(layerModels, layerContracts)
		facts.addModelReturnStates(layerModels)
		// The layer solver reads declared nilability through the same
		// merged sets, so a layer's own imports are declared as they are
		// for a root (DEVELOP-7388); Lookup still puts a contract first.
		if options.LoadNilabilityFacts {
			facts.contracts = facts.contracts.Merge(layerContracts)
			facts.models = facts.models.Merge(layerModels)
		}
	}
	var layerPaths []string
	for _, layer := range layers {
		for _, pkg := range layer {
			layerPaths = append(layerPaths, pkg.ID)
		}
	}
	slices.Sort(layerPaths)
	facts.layers = cache.DigestOf([]byte(strings.Join(layerPaths, "\x00")))
	// A package session keeps facts across edits to its roots, so it
	// leaves root facts to the tiers.
	var groupRoots []*packages.Package
	if options.rootEffectLayer {
		groupRoots = roots
	}
	groups := effectHeightGroups(groupRoots, layers, variants)
	var solveNilability map[*packages.Package]bool
	if options.LoadNilabilityFacts {
		var err error
		solveNilability, err = nilabilityLayerPackages(groupRoots, rootSources, layers)
		if err != nil {
			return err
		}
		for _, variant := range variants {
			solveNilability[variant] = true
		}
		facts.layerNilability = make(map[string]bool)
	}
	// Every height group reads declared fields through one index, so a
	// declaring package read at several heights is walked once
	// (DEVELOP-7389). The facts outlive this solve; the index does not.
	fieldOwners := newLayerFieldOwners()
	if options.LoadNilabilityFacts {
		loaded := slices.Clone(variants)
		for _, layer := range layers {
			loaded = append(loaded, layer...)
		}
		facts.noteNilabilityWriters(roots, loaded, prefixes)
	}
	var deferredNilability []*packages.Package
	for _, group := range groups {
		var nilabilityGroup []*packages.Package
		for _, pkg := range group {
			if solveNilability[pkg] {
				nilabilityGroup = append(nilabilityGroup, pkg)
				facts.layerNilability[pkg.ID] = true
			}
		}
		// A session rebuild solves the nilability of its few fresh
		// packages in one wave after the height groups, which builds one
		// SSA program instead of one per height; the wave orders its
		// packages by import itself. The other analyses keep the height
		// groups, where a lower group's facts, contracts first, are known.
		if rootsCoverLayers {
			deferredNilability = append(deferredNilability, nilabilityGroup...)
			nilabilityGroup = nil
		}
		if err := addEffectLayer(
			ctx,
			group,
			facts,
			options.LoadPurityFacts,
			nilabilityGroup,
			fieldOwners,
		);
			err != nil {
			return err
		}
	}
	if len(deferredNilability) > 0 {
		if err := addNilabilityFacts(
			ctx,
			deferredNilability,
			facts,
			fieldOwners,
			recordedNoReturn(facts),
		);
			err != nil {
			return err
		}
	}
	return nil
}

// reachedPackagePaths returns the paths of every package reachable from
// packages_, themselves included.
func reachedPackagePaths(packages_ []*packages.Package) map[string]bool {
	result := make(map[string]bool)
	packages.Visit(
		packages_,
		nil,
		func(pkg *packages.Package) {
			result[pkg.PkgPath] = true
		},
	)
	return result
}

// pathsCovered reports whether every path in paths is in covering.
func pathsCovered(paths, covering map[string]bool) bool {
	for path := range paths {
		if !covering[path] {
			return false
		}
	}
	return true
}

// nilabilityLayerPackages selects the packages whose nilability the effect
// layers solve: every loaded import, the roots the rule tier does not run,
// and the roots any of those imports. The rule tier solves the other roots
// and test variants once, for both their rules and their facts, in import
// order. A root solved here has the same summaries either way, since both
// solve it against the facts of everything it imports.
func nilabilityLayerPackages(
	roots []*packages.Package,
	rootSources PackageSourceSet,
	layers [][]*packages.Package,
) (map[*packages.Package]bool, error) {
	// The rule tier skips a root with no well-typed, non-generated file of
	// its own, so the layers solve it.
	typed := slices.DeleteFunc(
		slices.Clone(roots),
		func(root *packages.Package) bool {
			return root == nil || root.Types == nil || root.TypesInfo == nil
		},
	)
	files, err := canonicalTypedFiles(typed, rootSources)
	if err != nil {
		return nil, err
	}
	tierRuns := make(map[*packages.Package]bool)
	for _, pkg := range eligibleSSAPackages(typed, files, nil) {
		tierRuns[pkg] = true
	}
	rootsByPath := make(map[string]*packages.Package)
	var pending []*packages.Package
	for _, root := range roots {
		if root == nil || root.Types == nil {
			continue
		}
		if root.ForTest == "" {
			rootsByPath[root.PkgPath] = root
		}
		if !tierRuns[root] {
			pending = append(pending, root)
		}
	}
	for _, layer := range layers {
		for _, pkg := range layer {
			if pkg != nil && pkg.Types != nil {
				pending = append(pending, pkg)
			}
		}
	}
	// A selected package needs the facts of every root it imports.
	selected := make(map[*packages.Package]bool)
	for len(pending) > 0 {
		pkg := pending[len(pending) - 1]
		pending = pending[:len(pending) - 1]
		if selected[pkg] {
			continue
		}
		selected[pkg] = true
		for _, imported := range pkg.Types.Imports() {
			if root, found := rootsByPath[imported.Path()]; found {
				pending = append(pending, root)
			}
		}
	}
	return selected, nil
}

// addEffectLayer adds the facts of packages whose imports' facts are known.
func addEffectLayer(
	ctx context.Context,
	layer []*packages.Package,
	facts *nativeEffectFacts,
	purity bool,
	nilabilityPackages []*packages.Package,
	fieldOwners *contracts.FieldOwners,
) error {
	analysis := newNoReturnAnalysis(ctx, layer, facts)
	analysis.buildAll()
	if err := ctx.Err(); err != nil {
		return err
	}
	facts.addNoReturns(analysis)
	facts.addRecoverHandlers(layer)
	parameterEffects := newParameterEffectAnalysis(ctx, layer, facts, analysis)
	parameterEffects.buildAll()
	if err := ctx.Err(); err != nil {
		return err
	}
	facts.addParameterEffects(parameterEffects)
	writerBorrows := newWriterBorrowAnalysis(ctx, layer, facts)
	writerBorrows.buildAll()
	if err := ctx.Err(); err != nil {
		return err
	}
	facts.addWriterBorrows(writerBorrows)
	returnStates := newReturnStateAnalysis(ctx, layer, facts, analysis)
	managedResults := newManagedResultAnalysis(ctx, layer, facts, analysis, returnStates)
	managedResults.buildAll()
	if err := ctx.Err(); err != nil {
		return err
	}
	facts.addCleanupManagedResults(managedResults)
	httpBodies := newHTTPBodyAnalysis(ctx, layer, facts, analysis)
	httpBodies.buildAll()
	facts.addHTTPBodies(httpBodies)
	httpResponses := newHTTPResponseResultAnalysis(ctx, layer, facts, analysis)
	httpResponses.buildAll()
	facts.addHTTPResponseResults(httpResponses)
	facts.addExecCommandResults(layer)
	returnStates.buildAll()
	facts.addReturnStates(returnStates)
	facts.addResultStates(returnStates)
	if purity {
		if err := addPurityFacts(ctx, layer, facts, true); err != nil {
			return err
		}
	}
	if len(nilabilityPackages) > 0 {
		if err := addNilabilityFacts(
			ctx,
			nilabilityPackages,
			facts,
			fieldOwners,
			recordedNoReturn(facts),
		);
			err != nil {
			return err
		}
	}
	return ctx.Err()
}

// effectHeightGroups orders the roots and their loaded imports for effect
// analysis by the length of the longest local import chain below each
// package, then variants, then the roots' test variants. Each package is
// analyzed after everything it imports, whether or not the run lists it as
// a root, so its facts depend only on what it imports. Variants are type
// checked by a load of their own, so a root's test variant that imports
// one sees other objects, which it reads only through exported facts; a
// group of their own exports those before the roots' test variants are
// solved.
func effectHeightGroups(
	roots []*packages.Package,
	layers [][]*packages.Package,
	variants []*packages.Package,
) [][]*packages.Package {
	byPath := make(map[string][]*packages.Package)
	var tests []*packages.Package
	for _, pkg := range slices.Concat(append([][]*packages.Package{roots}, layers...)...) {
		switch {
		case pkg == nil || pkg.Types == nil:
		case pkg.ForTest != "" || pkg.Name == "main" && strings.HasSuffix(pkg.ID, ".test"):
			tests = append(tests, pkg)
		default:
			byPath[pkg.PkgPath] = append(byPath[pkg.PkgPath], pkg)
		}
	}
	heights := make(map[string]int)
	var height func(string) int
	height = func(path string) int {
		if value, found := heights[path]; found {
			return value
		}
		heights[path] = 0
		value := 0
		for _, pkg := range byPath[path] {
			for _, imported := range pkg.Types.Imports() {
				if _, local := byPath[imported.Path()]; local {
					value = max(value, height(imported.Path()) + 1)
				}
			}
		}
		heights[path] = value
		return value
	}
	var groups [][]*packages.Package
	for _, path := range slices.Sorted(maps.Keys(byPath)) {
		level := height(path)
		for len(groups) <= level {
			groups = append(groups, nil)
		}
		groups[level] = append(groups[level], byPath[path]...)
	}
	if len(variants) > 0 {
		groups = append(groups, variants)
	}
	if len(tests) > 0 {
		groups = append(groups, tests)
	}
	return groups
}

func effectTypePackages(roots []*packages.Package) []*types.Package {
	seen := make(map[*types.Package]struct{})
	result := make([]*types.Package, 0)
	var visit func(*types.Package)
	visit = func(package_ *types.Package) {
		if package_ == nil || package_.Path() == "" {
			return
		}
		if _, found := seen[package_]; found {
			return
		}
		seen[package_] = struct{}{}
		result = append(result, package_)
		for _, imported := range package_.Imports() {
			visit(imported)
		}
	}
	for _, root := range roots {
		if root != nil {
			visit(root.Types)
		}
	}
	sort.SliceStable(
		result,
		func(left, right int) bool {
			return result[left].Path() < result[right].Path()
		},
	)
	return result
}

func effectModulePrefixes(roots []*packages.Package) []string {
	prefixes := make([]string, 0)
	seenModules := make(map[string]struct{})
	seenPackages := make(map[*packages.Package]struct{})
	work := append([]*packages.Package(nil), roots...)
	for len(work) != 0 {
		pkg := work[len(work) - 1]
		work = work[:len(work) - 1]
		if pkg == nil {
			continue
		}
		if _, found := seenPackages[pkg]; found {
			continue
		}
		seenPackages[pkg] = struct{}{}
		module := pkg.Module
		if effectModuleProvidesLocalSource(module) {
			if _, found := seenModules[module.Path]; !found {
				seenModules[module.Path] = struct{}{}
				prefixes = append(prefixes, module.Path)
			}
		}
		paths := make([]string, 0, len(pkg.Imports))
		for path := range pkg.Imports {
			paths = append(paths, path)
		}
		sort.Sort(sort.Reverse(sort.StringSlice(paths)))
		for _, path := range paths {
			work = append(work, pkg.Imports[path])
		}
	}
	sort.Strings(prefixes)
	return prefixes
}

func effectModuleProvidesLocalSource(module *packages.Module) bool {
	if module == nil || module.Path == "" {
		return false
	}
	if module.Main {
		return true
	}
	return module.Replace != nil && module.Replace.Dir != "" && module.Replace.Version == ""
}

// typedLocalImports returns the packages at paths in the roots' package
// graph, each loaded from source with its syntax and type information, or
// false when any of them was not.
func typedLocalImports(roots []*packages.Package, paths []string) ([]*packages.Package, bool) {
	wanted := make(map[string]bool, len(paths))
	for _, path := range paths {
		wanted[path] = true
	}
	found := make(map[string]*packages.Package, len(paths))
	packages.Visit(
		roots,
		nil,
		func(pkg *packages.Package) {
			if wanted[pkg.PkgPath] && pkg.ID == pkg.PkgPath {
				found[pkg.PkgPath] = pkg
			}
		},
	)
	result := make([]*packages.Package, 0, len(paths))
	for _, path := range paths {
		pkg := found[path]
		if pkg == nil || pkg.Types == nil || pkg.TypesInfo == nil || len(pkg.Syntax) == 0 {
			return nil, false
		}
		result = append(result, pkg)
	}
	return result, true
}

// localEffectClosure returns the paths of the local packages that roots
// import, directly or through other local packages, by the package graph,
// marking each seen. It follows only local imports, as the breadth-first
// rounds over each layer's imports did, so a local package reached only
// through a third-party one is not a layer.
func localEffectClosure(
	roots []*packages.Package,
	prefixes []string,
	seen map[string]struct{},
) ([]string, error) {
	imports := make(map[string]struct{})
	visited := make(map[*packages.Package]bool)
	var visit func(*packages.Package) error
	visit = func(pkg *packages.Package) error {
		if pkg == nil || visited[pkg] {
			return nil
		}
		visited[pkg] = true
		for _, path := range sortedImportPaths(pkg) {
			imported := pkg.Imports[path]
			if imported == nil {
				continue
			}
			if imported.PkgPath == "" {
				return fmt.Errorf(
					"package %q imports %q without a package path",
					pkg.ID,
					imported.ID,
				)
			}
			if !effectPathWithinModules(imported.PkgPath, prefixes) {
				continue
			}
			if _, found := seen[imported.PkgPath]; !found {
				seen[imported.PkgPath] = struct{}{}
				imports[imported.PkgPath] = struct{}{}
			}
			if err := visit(imported); err != nil {
				return err
			}
		}
		return nil
	}
	for _, root := range roots {
		if err := visit(root); err != nil {
			return nil, err
		}
	}
	return slices.Sorted(maps.Keys(imports)), nil
}

func localEffectImports(
	packages_ []*packages.Package,
	prefixes []string,
	seen map[string]struct{},
) []string {
	imports := make(map[string]struct{})
	for _, pkg := range packages_ {
		if pkg == nil || pkg.Types == nil {
			continue
		}
		for _, imported := range pkg.Types.Imports() {
			path := imported.Path()
			if !effectPathWithinModules(path, prefixes) {
				continue
			}
			if _, found := seen[path]; found {
				continue
			}
			seen[path] = struct{}{}
			imports[path] = struct{}{}
		}
	}
	result := make([]string, 0, len(imports))
	for path := range imports {
		result = append(result, path)
	}
	sort.Strings(result)
	return result
}

func effectPathWithinModules(path string, prefixes []string) bool {
	for _, prefix := range prefixes {
		if path == prefix || strings.HasPrefix(path, prefix + "/") {
			return true
		}
	}
	return false
}

// listedEffectLayers identifies, from a listing with every dependency, the
// local packages a full load's effect layers load: those of the roots'
// modules and directory replacements that the roots reach through local
// imports and that are not roots themselves. It follows the same imports
// as the layer loads, so it equals what a full load would load, without
// depending on which roots a run loads.
func listedEffectLayers(
	roots []*packages.Package,
	prefixes []string,
	loadEffectFacts bool,
) (cache.Digest, error) {
	if !loadEffectFacts {
		return cache.DigestOf(nil), nil
	}
	seen := make(map[string]struct{})
	for _, root := range roots {
		if root != nil && root.PkgPath != "" {
			seen[root.PkgPath] = struct{}{}
		}
	}
	layers, err := localEffectClosure(roots, prefixes, seen)
	if err != nil {
		return cache.Digest{}, err
	}
	return cache.DigestOf([]byte(strings.Join(layers, "\x00"))), nil
}
