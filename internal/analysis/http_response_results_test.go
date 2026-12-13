package analysis

import (
	"context"
	"go/types"
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
	"golang.org/x/tools/go/packages"
)

func TestHTTPResponseResultAnalysisFollowsOwnedResponses(t *testing.T) {
	t.Parallel()

	package_ := returnStateTestPackage(
		t,
		`package fixture

import (
	"bufio"
	"io"
	"log"
	"net/http"
)

var holder *http.Response

func consume(response *http.Response) { _ = response.Body.Close() }

func External(url string) (*http.Response, error)

func Direct(url string) (*http.Response, error) {
	response, err := http.Get(url)
	if err != nil { return nil, err }
	if response.StatusCode >= 500 {
		_ = response.Body.Close()
		return nil, err
	}
	return response, nil
}

func Delegated(url string) (*http.Response, error) { return Direct(url) }
func Tail(url string) (*http.Response, error) { return http.Get(url) }
func Wrapped(url string) (*http.Response, error) { return External(url) }

func Single(url string) *http.Response {
	response, _ := http.Get(url)
	return response
}

func SingleCall(url string) (*http.Response, error) { return Single(url), nil }

func Declared(url string) (*http.Response, error) {
	var response *http.Response
	var err error
	response, err = http.Get(url)
	if nil == response { return nil, err }
	return response, err
}

func Spec(url string) (*http.Response, error) {
	var response, err = http.Get(url)
	return response, err
}

func Borrowed(url string) (*http.Response, error) {
	response, err := http.Get(url)
	if err != nil { return nil, err }
	log.Printf("%v", response)
	return response, nil
}

func Nil(string) (*http.Response, error) { return nil, nil }
func Param(response *http.Response) (*http.Response, error) { return response, nil }
func Global() (*http.Response, error) { return holder, nil }
func Composite() (*http.Response, error) { return &http.Response{}, nil }
func Dynamic(fetch func() (*http.Response, error)) (*http.Response, error) { return fetch() }
func Read(reader *bufio.Reader) (*http.Response, error) { return http.ReadResponse(reader, nil) }

func Recursive(url string, again bool) (*http.Response, error) {
	if again { return Recursive(url, false) }
	return http.Get(url)
}

func Named(url string) (response *http.Response, err error) {
	response, err = http.Get(url)
	return
}

func Deferred(url string) (*http.Response, error) {
	response, err := http.Get(url)
	if err != nil { return nil, err }
	defer response.Body.Close()
	return response, nil
}

func Captured(url string) (*http.Response, error) {
	response, err := http.Get(url)
	run := func() { log.Println(response.Status) }
	run()
	return response, err
}

func Stored(url string) (*http.Response, error) {
	response, err := http.Get(url)
	holder = response
	return response, err
}

func Twice(url string) (*http.Response, error) {
	response, err := http.Get(url)
	if err != nil { return nil, err }
	_ = response.Body.Close()
	response, err = http.Get(url)
	return response, err
}

func Compared(url string, other *http.Response) (*http.Response, error) {
	response, err := http.Get(url)
	if response != other { return nil, err }
	return response, err
}

func ReadBody(url string) (*http.Response, error) {
	response, err := http.Get(url)
	if err != nil { return nil, err }
	_, _ = io.ReadAll(response.Body)
	return response, nil
}

func Passed(url string) (*http.Response, error) {
	response, err := http.Get(url)
	if err != nil { return nil, err }
	consume(response)
	return response, nil
}

func PassedDynamic(url string, use func(*http.Response)) (*http.Response, error) {
	response, err := http.Get(url)
	if err != nil { return nil, err }
	use(response)
	return response, nil
}

func Loop(url string) (*http.Response, error) {
	response, err := http.Get(url)
	for index := 0; index < 2; index++ {
		if index == 1 { return response, err }
		log.Println(response.Body)
	}
	return nil, err
}

func Sent(url string, sink chan<- *http.Response) (*http.Response, error) {
	response, err := http.Get(url)
	sink <- response
	return response, err
}

func Paired(url string) (*http.Response, error) {
	response, err := http.Get(url)
	_, alias := 0, response
	_ = alias
	return response, err
}

func NamedDeferred(url string) (result *http.Response, err error) {
	defer func() { _ = result }()
	response, err := http.Get(url)
	if err != nil { return nil, err }
	return response, nil
}

func Written(url string, writer io.Writer) (*http.Response, error) {
	response, err := http.Get(url)
	if err != nil { return nil, err }
	_ = response.Write(writer)
	return response, nil
}

func check(url string) error {
	if url == "" { return io.EOF }
	return nil
}

func SingleChecked(url string) (*http.Response, error) { return Single(url), check(url) }

func NotOwned(url string) (*http.Response, error) { return Nil(url) }
`,
	)
	ctx := context.Background()
	packages_ := []*packages.Package{package_}
	noReturns := newNoReturnAnalysis(ctx, packages_, nil)
	facts := newNativeEffectFacts()
	external, _ := package_.Types.Scope().Lookup("External").(*types.Func)
	facts.httpResponses[stableFunctionIdentity(external)] = map[int]struct{}{0: {}}
	analysis := newHTTPResponseResultAnalysis(ctx, packages_, facts, noReturns)
	analysis.buildAll()

	owned := func(name string) bool {
		function, _ := package_.Types.Scope().Lookup(name).(*types.Func)
		_, found := analysis.summaries[function][0]
		return found
	}
	for _, name := range
		[]string{
			"Direct",
			"Delegated",
			"Tail",
			"Wrapped",
			"Single",
			"SingleCall",
			"Borrowed",
		} {
		if !owned(name) {
			t.Fatalf("%s result is not an owned response", name)
		}
	}
	for _, name := range
		[]string{
			"Declared",
			"Spec",
			"Nil",
			"Param",
			"Global",
			"Composite",
			"Dynamic",
			"Read",
			"Recursive",
			"Named",
			"Deferred",
			"Captured",
			"Stored",
			"Twice",
			"Compared",
			"ReadBody",
			"Passed",
			"PassedDynamic",
			"Loop",
			"Sent",
			"Paired",
			"NamedDeferred",
			"Written",
			"SingleChecked",
			"NotOwned",
		} {
		if owned(name) {
			t.Fatalf("%s result is unexpectedly an owned response", name)
		}
	}
	direct, _ := package_.Types.Scope().Lookup("Direct").(*types.Func)
	if _, found := analysis.summaries[direct][1]; found {
		t.Fatal("the error result is unexpectedly an owned response")
	}

	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	stopped := newHTTPResponseResultAnalysis(cancelled, packages_, facts, noReturns)
	stopped.buildAll()
	if len(stopped.summaries) != 0 {
		t.Fatalf("cancelled analysis summaries = %#v", stopped.summaries)
	}
}

func TestOwnedHTTPResponseFactsIntersectPackageVariants(t *testing.T) {
	t.Parallel()

	first := effectTestFunction("example.com/project/remote", "Fetch")
	second := effectTestFunction("example.com/project/remote", "Fetch")
	analysis := &httpResponseResultAnalysis{
		definitions: []httpResponseResultDefinition{{function: first}, {function: second}},
		summaries: map[*types.Func]map[int]struct{}{first: {0: {}}},
	}
	facts := newNativeEffectFacts()
	facts.httpResponses[stableFunctionIdentity(first)] = map[int]struct{}{0: {}}
	facts.addHTTPResponseResults(analysis)
	if facts.OwnedHTTPResponseResult(first, 0) {
		t.Fatal("owned response survived a disagreeing package variant")
	}
	analysis.summaries[second] = map[int]struct{}{0: {}}
	facts.addHTTPResponseResults(analysis)
	if !facts.OwnedHTTPResponseResult(second, 0) || facts.OwnedHTTPResponseResult(second, 1) {
		t.Fatal("owned response did not survive agreeing package variants")
	}
	var missing *nativeEffectFacts
	if missing.OwnedHTTPResponseResult(first, 0) ||
		facts.OwnedHTTPResponseResult(nil, 0) ||
		facts.OwnedHTTPResponseResult(first, -1) {
		t.Fatal("an incomplete query matched an owned response")
	}

	changed := cloneNativeEffectFacts(facts)
	if changed.digest() != facts.digest() {
		t.Fatal("a cloned owned response changed the digest")
	}
	changed.httpResponses[stableFunctionIdentity(first)][1] = struct{}{}
	changed.httpResponses["example.com/project/remote.Other"] = map[int]struct{}{0: {}}
	if changed.digest() == facts.digest() {
		t.Fatal("effect fact digest ignored an owned response change")
	}
}

func TestHTTPBodyFactsIntersectPackageVariants(t *testing.T) {
	t.Parallel()

	first := effectTestFunction("example.com/project/remote", "Close")
	second := effectTestFunction("example.com/project/remote", "Close")
	analysis := &httpBodyAnalysis{
		definitions: map[*types.Func]*httpBodyDefinition{
			first: {
				summaries: map[int]rules.HTTPBodyEffect{
					0: rules.HTTPBodyEnded,
					1: rules.HTTPBodyBorrowed,
				},
			},
			second: {
				summaries: map[int]rules.HTTPBodyEffect{
					0: rules.HTTPBodyEnded,
					1: rules.HTTPBodyEnded,
				},
			},
		},
	}
	facts := newNativeEffectFacts()
	facts.addHTTPBodies(analysis)
	if facts.HTTPBodyEffect(first, 0) != rules.HTTPBodyEnded ||
		facts.HTTPBodyEffect(second, 1) != rules.HTTPBodyUnknown {
		t.Fatalf("merged body effects = %#v", facts.httpBodies)
	}
	changed := cloneNativeEffectFacts(facts)
	changed.httpBodies[stableFunctionIdentity(first)][0] = rules.HTTPBodyBorrowed
	if facts.digest() == changed.digest() {
		t.Fatal("effect fact digest ignored a body effect change")
	}
}
