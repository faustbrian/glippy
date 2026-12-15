package rulecatalog_test

import (
	"reflect"
	"testing"
)

// TestHTTPResponseBodyNotClosedReadsHelperShortCircuitClosesAsConditional
// covers a helper whose body Close, or closing call, sits on the right
// of && or || in one control-flow node: it runs only when the left
// operand does not decide the result. When a blank assignment discards
// the value through parentheses, ! and binary operators alone, the
// summary borrows the body, so its caller keeps the obligation and a
// factory that calls it still owns the response. When the value may
// reach a callee or the helper's result, through a call, a return, a
// condition or an assignment to a variable or field, the caller may
// learn whether the body closed, so the summary is unknown and the
// caller stays silent. A Close on the left, or one behind a nil guard
// of the response or its body, runs whenever there is a body to close,
// and a possible hand-off there still hands it off.
func TestHTTPResponseBodyNotClosedReadsHelperShortCircuitClosesAsConditional(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"io"
	"net/http"
)

var kept *http.Response

func use(bool) {}

func check(value bool) bool { return value }

func set(target *bool, value bool) { *target = value }

func closeAll(response *http.Response) bool { return response.Body.Close() == nil }

func keep(response *http.Response) bool { kept = response; return true }

func andHelper(response *http.Response, flag bool) { _ = flag && response.Body.Close() == nil }

func orHelper(response *http.Response, flag bool) { _ = flag || response.Body.Close() == nil }

func negatedHelper(response *http.Response, flag bool) {
	_ = !(flag && response.Body.Close() == nil)
}

func comparedHelper(response *http.Response, flag, other bool) {
	_ = (flag && response.Body.Close() == nil) == other
}

func blankCallHelper(response *http.Response, flag bool) {
	_ = check(flag && response.Body.Close() == nil)
}

func recordHelper(response *http.Response, flag bool) {
	_ = flag && check(response.Body.Close() == nil)
}

func closeCount(response *http.Response) int { response.Body.Close(); return 1 }

func negativeHelper(response *http.Response, flag bool) { _ = flag && -closeCount(response) < 0 }

func storeHelper(response *http.Response, flag bool, loaded *bool) {
	set(loaded, flag && response.Body.Close() == nil)
}

func returnHelper(response *http.Response, flag bool) bool {
	return flag && response.Body.Close() == nil
}

func argumentHelper(response *http.Response, flag bool) { use(flag && response.Body.Close() == nil) }

func conditionHelper(response *http.Response, flag bool) {
	if flag && response.Body.Close() != nil { return }
}

func loopHelper(response *http.Response, flag bool) {
	for flag && response.Body.Close() != nil { flag = false }
}

func bodyHelper(body io.ReadCloser, flag bool) { _ = flag && body.Close() == nil }

func viaHelper(response *http.Response, flag bool) { _ = flag && closeAll(response) }

func otherGuardHelper(response, other *http.Response) {
	_ = other == nil || response.Body.Close() == nil
}

func otherBodyGuardHelper(response, other *http.Response) {
	_ = other.Body == nil || response.Body.Close() == nil
}

func fieldGuardHelper(response *http.Response) {
	_ = response.Request != nil && response.Body.Close() == nil
}

func comparisonGuardHelper(response, other *http.Response) {
	_ = response.Body != other.Body && response.Body.Close() == nil
}

func invertedGuardHelper(response *http.Response) {
	_ = response.Body == nil && response.Body.Close() == nil
}

func nestedHelper(response *http.Response, flag bool) {
	_ = flag && (response != nil && response.Body.Close() == nil)
}

func leftHelper(response *http.Response, flag bool) { _ = response.Body.Close() == nil && flag }

func responseOrGuardHelper(response *http.Response) {
	_ = response == nil || response.Body.Close() == nil
}

func responseAndGuardHelper(response *http.Response) {
	_ = (response) != nil && response.Body.Close() == nil
}

func bodyOrGuardHelper(response *http.Response) {
	_ = response.Body == nil || response.Body.Close() == nil
}

func bodyAndGuardHelper(response *http.Response) {
	_ = response.Body != nil && response.Body.Close() == nil
}

func conditionGuardHelper(response *http.Response) {
	if response.Body != nil && response.Body.Close() != nil { return }
}

func comparedCloseHelper(response *http.Response) { _ = nil != response.Body.Close() }

func chainedGuardHelper(response *http.Response) {
	_ = response != nil && response.Body != nil && response.Body.Close() == nil
}

func chainedOrGuardHelper(response *http.Response) {
	_ = response == nil || response.Body == nil || response.Body.Close() == nil
}

func reversedGuardHelper(response *http.Response) { _ = nil != response && response.Body.Close() == nil }

func negatedGuardHelper(response *http.Response) {
	_ = !(response == nil) && response.Body.Close() == nil
}

func negatedBodyGuardHelper(response *http.Response) {
	_ = !(response.Body != nil) || response.Body.Close() == nil
}

func flagGuardHelper(response *http.Response, flag bool) {
	_ = flag && response != nil && response.Body.Close() == nil
}

func readCloserGuardHelper(body io.ReadCloser) { _ = body == nil || body.Close() == nil }

func viaGuardHelper(response *http.Response) { _ = response != nil && closeAll(response) }

func laterHelper(response *http.Response, flag bool) {
	_ = flag && response.Body.Close() == nil
	response.Body.Close()
}

func discardHelper(response *http.Response) bool {
	return response.StatusCode != http.StatusOK && response.Body.Close() == nil
}

func assignHelper(response *http.Response, flag bool) bool {
	closed := flag && response.Body.Close() == nil
	return closed
}

type outcome struct{ closed bool }

func fieldHelper(response *http.Response, flag bool, result *outcome) {
	result.closed = flag && response.Body.Close() == nil
}

func maybeClose(response *http.Response, flag bool) { _ = flag && response.Body.Close() == nil }

func fetch(flag bool) (*http.Response, error) {
	response, err := http.Get("https://example.com/fetch")
	if err != nil { return nil, err }
	maybeClose(response, flag)
	return response, nil
}

func handOffHelper(response *http.Response, flag bool) { _ = flag && keep(response) }

func coverHelper(response *http.Response, flag bool) {
	_ = (flag && response.Body.Close() == nil) || response.Body.Close() == nil
}

func splitCoverHelper(response *http.Response, flag bool) {
	_ = flag && response.Body.Close() == nil
	_ = !flag && response.Body.Close() == nil
}

func mark(target *bool) bool { *target = true; return true }

func markHelper(response *http.Response, flag bool, closed *bool) {
	_ = flag && response.Body.Close() == nil && mark(closed)
}

func earlyCallHelper(response *http.Response, flag bool) {
	_ = check(flag) && response.Body.Close() == nil
}

func callAnd(flag bool) {
	response, err := http.Get("https://example.com/and")
	if err != nil { return }
	andHelper(response, flag)
}

func callOr(flag bool) {
	response, err := http.Get("https://example.com/or")
	if err != nil { return }
	orHelper(response, flag)
}

func callNegated(flag bool) {
	response, err := http.Get("https://example.com/negated")
	if err != nil { return }
	negatedHelper(response, flag)
}

func callCompared(flag, other bool) {
	response, err := http.Get("https://example.com/compared")
	if err != nil { return }
	comparedHelper(response, flag, other)
}

func callBlankCall(flag bool) {
	response, err := http.Get("https://example.com/blank-call")
	if err != nil { return }
	blankCallHelper(response, flag)
}

func callRecord(flag bool) {
	response, err := http.Get("https://example.com/record")
	if err != nil { return }
	recordHelper(response, flag)
}

func callNegative(flag bool) {
	response, err := http.Get("https://example.com/negative")
	if err != nil { return }
	negativeHelper(response, flag)
}

func callStore(flag bool) {
	response, err := http.Get("https://example.com/store")
	if err != nil { return }
	var loaded bool
	storeHelper(response, flag, &loaded)
	if loaded { return }
	response.Body.Close()
}

func callReturn(flag bool) {
	response, err := http.Get("https://example.com/return")
	if err != nil { return }
	_ = returnHelper(response, flag)
}

func callArgument(flag bool) {
	response, err := http.Get("https://example.com/argument")
	if err != nil { return }
	argumentHelper(response, flag)
}

func callCondition(flag bool) {
	response, err := http.Get("https://example.com/condition")
	if err != nil { return }
	conditionHelper(response, flag)
}

func callLoop(flag bool) {
	response, err := http.Get("https://example.com/loop")
	if err != nil { return }
	loopHelper(response, flag)
}

func callBody(flag bool) {
	response, err := http.Get("https://example.com/body")
	if err != nil { return }
	bodyHelper(response.Body, flag)
}

func callVia(flag bool) {
	response, err := http.Get("https://example.com/via")
	if err != nil { return }
	viaHelper(response, flag)
}

func callOtherGuard(other *http.Response) {
	response, err := http.Get("https://example.com/other-guard")
	if err != nil { return }
	otherGuardHelper(response, other)
}

func callOtherBodyGuard(other *http.Response) {
	response, err := http.Get("https://example.com/other-body-guard")
	if err != nil { return }
	otherBodyGuardHelper(response, other)
}

func callFieldGuard() {
	response, err := http.Get("https://example.com/field-guard")
	if err != nil { return }
	fieldGuardHelper(response)
}

func callComparisonGuard(other *http.Response) {
	response, err := http.Get("https://example.com/comparison-guard")
	if err != nil { return }
	comparisonGuardHelper(response, other)
}

func callInvertedGuard() {
	response, err := http.Get("https://example.com/inverted-guard")
	if err != nil { return }
	invertedGuardHelper(response)
}

func callNested(flag bool) {
	response, err := http.Get("https://example.com/nested")
	if err != nil { return }
	nestedHelper(response, flag)
}

func callLeft(flag bool) {
	response, err := http.Get("https://example.com/left")
	if err != nil { return }
	leftHelper(response, flag)
}

func callResponseOrGuard() {
	response, err := http.Get("https://example.com/response-or")
	if err != nil { return }
	responseOrGuardHelper(response)
}

func callResponseAndGuard() {
	response, err := http.Get("https://example.com/response-and")
	if err != nil { return }
	responseAndGuardHelper(response)
}

func callBodyOrGuard() {
	response, err := http.Get("https://example.com/body-or")
	if err != nil { return }
	bodyOrGuardHelper(response)
}

func callBodyAndGuard() {
	response, err := http.Get("https://example.com/body-and")
	if err != nil { return }
	bodyAndGuardHelper(response)
}

func callConditionGuard() {
	response, err := http.Get("https://example.com/condition-guard")
	if err != nil { return }
	conditionGuardHelper(response)
}

func callComparedClose() {
	response, err := http.Get("https://example.com/compared-close")
	if err != nil { return }
	comparedCloseHelper(response)
}

func callChainedGuard() {
	response, err := http.Get("https://example.com/chained-guard")
	if err != nil { return }
	chainedGuardHelper(response)
}

func callChainedOrGuard() {
	response, err := http.Get("https://example.com/chained-or-guard")
	if err != nil { return }
	chainedOrGuardHelper(response)
}

func callReversedGuard() {
	response, err := http.Get("https://example.com/reversed-guard")
	if err != nil { return }
	reversedGuardHelper(response)
}

func callNegatedGuard() {
	response, err := http.Get("https://example.com/negated-guard")
	if err != nil { return }
	negatedGuardHelper(response)
}

func callNegatedBodyGuard() {
	response, err := http.Get("https://example.com/negated-body-guard")
	if err != nil { return }
	negatedBodyGuardHelper(response)
}

func callFlagGuard(flag bool) {
	response, err := http.Get("https://example.com/flag-guard")
	if err != nil { return }
	flagGuardHelper(response, flag)
}

func callReadCloserGuard() {
	response, err := http.Get("https://example.com/read-closer-guard")
	if err != nil { return }
	readCloserGuardHelper(response.Body)
}

func callViaGuard() {
	response, err := http.Get("https://example.com/via-guard")
	if err != nil { return }
	viaGuardHelper(response)
}

func callLater(flag bool) {
	response, err := http.Get("https://example.com/later")
	if err != nil { return }
	laterHelper(response, flag)
}

func callDiscard() {
	response, err := http.Get("https://example.com/discard")
	if err != nil { return }
	if discardHelper(response) { return }
	response.Body.Close()
}

func callAssign(flag bool) {
	response, err := http.Get("https://example.com/assign")
	if err != nil { return }
	_ = assignHelper(response, flag)
}

func callField(flag bool, result *outcome) {
	response, err := http.Get("https://example.com/field")
	if err != nil { return }
	fieldHelper(response, flag, result)
}

func callFetch(flag bool) {
	response, err := fetch(flag)
	if err != nil { return }
	_ = response.StatusCode
}

func callFetchClosed(flag bool) {
	response, err := fetch(flag)
	if err != nil { return }
	response.Body.Close()
}

func callHandOff(flag bool) {
	response, err := http.Get("https://example.com/hand-off")
	if err != nil { return }
	handOffHelper(response, flag)
}

func callCover(flag bool) {
	response, err := http.Get("https://example.com/cover")
	if err != nil { return }
	coverHelper(response, flag)
}

func callSplitCover(flag bool) {
	response, err := http.Get("https://example.com/split-cover")
	if err != nil { return }
	splitCoverHelper(response, flag)
}

func callMark(flag bool) {
	response, err := http.Get("https://example.com/mark")
	if err != nil { return }
	var closed bool
	markHelper(response, flag, &closed)
	if closed { return }
	response.Body.Close()
}

func callEarlyCall(flag bool) {
	response, err := http.Get("https://example.com/early-call")
	if err != nil { return }
	earlyCallHelper(response, flag)
}
`
	result := runHTTPResponseBodyNotClosed(t, input, "go1.25")
	if len(result.Files) != 1 {
		t.Fatalf("http-response-body-not-closed helper short-circuit result = %#v", result)
	}
	got := httpResponseDiagnosticFunctions(t, input, result.Files[0].Diagnostics)
	want := []string{
		"callAnd",
		"callOr",
		"callNegated",
		"callCompared",
		"callBody",
		"callVia",
		"callOtherGuard",
		"callOtherBodyGuard",
		"callFieldGuard",
		"callComparisonGuard",
		"callInvertedGuard",
		"callNested",
		"callFlagGuard",
		"callFetch",
		"callEarlyCall",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("helper short-circuit diagnostics = %#v, want %#v", got, want)
	}
}
