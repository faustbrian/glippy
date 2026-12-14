package rulecatalog_test

import (
	"context"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/config"
	"github.com/faustbrian/glippy/internal/contracts"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

func TestResourceUsedAfterCloseReportsDefinitelyClosedOperations(t *testing.T) {
	t.Parallel()

	input := `package sample

type resource struct{}

func open() (*resource, error) { return &resource{}, nil }
func openWithCallback(any) (*resource, error) { return &resource{}, nil }
func (*resource) Close() error { return nil }
func (*resource) Read([]byte) (int, error) { return 0, nil }
func (*resource) Write([]byte) (int, error) { return 0, nil }
func (*resource) ReadByte() (byte, error) { return 0, nil }
func (*resource) Sync() error { return nil }
func (*resource) Stat() error { return nil }
var escapedResource *resource

func direct() error {
	value, err := open()
	if err != nil { return err }
	if err := value.Close(); err != nil { return err }
	_, err = value.Read(nil)
	return err
}

func bothBranches(closeLeft bool) error {
	value, err := open()
	if err != nil { return err }
	if closeLeft {
		_ = value.Close()
	} else {
		_ = value.Close()
	}
	_, err = value.Write(nil)
	return err
}

func closeAfterUnknown() error {
	value, err := open()
	if err != nil { return err }
	escapedResource = value
	_ = value.Close()
	return value.Sync()
}

func afterDeferredHelper() error {
	value, err := open()
	if err != nil { return err }
	closeDeferred(value)
	_, err = value.ReadByte()
	return err
}

func callbackOwned() error {
	var value *resource
	value, err := openWithCallback(func() { _ = value.Close() })
	if err != nil { return err }
	_ = value.Close()
	return value.Stat()
}

func closeDeferred(value *resource) { defer value.Close() }
`
	result := runResourceUsedAfterClose(t, input, contracts.Set{})
	want := []struct {
		operation string
		close string
	}{
		{operation: "value.Read(nil)", close: "value.Close()"},
		{operation: "value.Write(nil)", close: ""},
		{operation: "value.Sync()", close: "value.Close()"},
		{operation: "value.ReadByte()", close: "closeDeferred(value)"},
		{operation: "value.Stat()", close: "value.Close()"},
	}
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != len(want) {
		t.Fatalf("resource-used-after-close result = %#v", result)
	}
	for index, expected := range want {
		diagnostic := result.Files[0].Diagnostics[index]
		start := nthIndex(input, expected.operation, 0)
		if diagnostic.RuleID != "resource-used-after-close" ||
			diagnostic.Range.Start != start ||
			diagnostic.Range.End != start + len(expected.operation) ||
			!strings.Contains(diagnostic.Message, "after it is closed") ||
			len(diagnostic.Fixes) != 0 {
			t.Fatalf("diagnostic[%d] = %#v", index, diagnostic)
		}
		if expected.close == "" {
			if len(diagnostic.Related) != 0 {
				t.Fatalf("diagnostic[%d] related = %#v", index, diagnostic.Related)
			}
			continue
		}
		closeStart := strings.LastIndex(input[:start], expected.close)
		if len(diagnostic.Related) != 1 ||
			diagnostic.Related[0].Range.Start != closeStart ||
			diagnostic.Related[0].Range.End != closeStart + len(expected.close) {
			t.Fatalf("diagnostic[%d] related = %#v", index, diagnostic.Related)
		}
	}
}

func TestResourceUsedAfterCloseTracksCleanupManagedResultAcquisitions(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"os"
	"testing"
)

func open(t *testing.T) *os.File {
	file, _ := os.Open("input")
	t.Cleanup(func() { _ = file.Close() })
	return file
}

func delegated(t *testing.T) *os.File { return open(t) }

func use(t *testing.T) {
	file := delegated(t)
	_ = file.Close()
	_, _ = file.Read(nil)
}
`
	result := runResourceUsedAfterClose(t, input, contracts.Set{})
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != 1 {
		t.Fatalf("cleanup-managed resource-used-after-close result = %#v", result)
	}
	diagnostic := result.Files[0].Diagnostics[0]
	start := strings.Index(input, "file.Read(nil)")
	if diagnostic.RuleID != "resource-used-after-close" ||
		diagnostic.Range.Start != start ||
		diagnostic.Range.End != start + len("file.Read(nil)") {
		t.Fatalf("cleanup-managed resource-used-after-close diagnostic = %#v", diagnostic)
	}
}

func TestResourceUsedAfterCloseRemainsConservative(t *testing.T) {
	t.Parallel()

	input := `package sample

type resource struct{}

func open() (*resource, error) { return &resource{}, nil }
func (*resource) Close() error { return nil }
func (*resource) Read([]byte) (int, error) { return 0, nil }
func (*resource) Reset() {}
func (*resource) Name() string { return "resource" }

func conditional(closeNow bool) error {
	value, err := open()
	if err != nil { return err }
	if closeNow { _ = value.Close() }
	_, err = value.Read(nil)
	return err
}

func deferred() error {
	value, err := open()
	if err != nil { return err }
	defer value.Close()
	_, err = value.Read(nil)
	return err
}

func asynchronous() error {
	value, err := open()
	if err != nil { return err }
	go value.Close()
	_, err = value.Read(nil)
	return err
}

func asynchronousHelper() error {
	value, err := open()
	if err != nil { return err }
	closeAsync(value)
	_, err = value.Read(nil)
	return err
}

func closeAsync(value *resource) { go value.Close() }

func mixedHelper(transfer bool) error {
	value, err := open()
	if err != nil { return err }
	_ = closeOrTransfer(value, transfer)
	_, err = value.Read(nil)
	return err
}

func closeOrTransfer(value *resource, transfer bool) *resource {
	if transfer {
		return value
	}
	_ = value.Close()
	return nil
}

func escaped() error {
	value, err := open()
	if err != nil { return err }
	consume(value)
	_, err = value.Read(nil)
	return err
}

func aliased() error {
	value, err := open()
	if err != nil { return err }
	alias := value
	_ = alias.Close()
	_, err = value.Read(nil)
	return err
}

func reset() error {
	value, err := open()
	if err != nil { return err }
	_ = value.Close()
	value.Reset()
	_, err = value.Read(nil)
	return err
}

func resetHelper() error {
	value, err := open()
	if err != nil { return err }
	_ = value.Close()
	reinitialize(value)
	_, err = value.Read(nil)
	return err
}

func reinitialize(value *resource) { value.Reset() }

func observed() error {
	value, err := open()
	if err != nil { return err }
	_ = value.Close()
	_ = value.Name()
	_, err = value.Read(nil)
	return err
}

func reacquired() error {
	value, err := open()
	if err != nil { return err }
	_ = value.Close()
	value, err = open()
	if err != nil { return err }
	_, err = value.Read(nil)
	return err
}

func methodValue() error {
	value, err := open()
	if err != nil { return err }
	closeValue := value.Close
	_ = closeValue
	_, err = value.Read(nil)
	return err
}

func consume(*resource) {}

type noErrorCloser struct{}
func openNoError() *noErrorCloser { return &noErrorCloser{} }
func (*noErrorCloser) Close() {}
func (*noErrorCloser) Read([]byte) (int, error) { return 0, nil }

func excludedCloseShape() error {
	value := openNoError()
	value.Close()
	_, err := value.Read(nil)
	return err
}
`
	result := runResourceUsedAfterClose(t, input, contracts.Set{})
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != 0 {
		t.Fatalf("conservative resource-used-after-close result = %#v", result)
	}
}

func TestResourceUsedAfterCloseConsumesProjectCloseContract(t *testing.T) {
	t.Parallel()

	input := `package sample

type resource struct{}

func open() (*resource, error) { return &resource{}, nil }
func (*resource) Close() error { return nil }
func (*resource) Read([]byte) (int, error) { return 0, nil }
func finish(*resource) {}

func run() error {
	value, err := open()
	if err != nil { return err }
	finish(value)
	_, err = value.Read(nil)
	return err
}
`
	set, err := contracts.ParseFiles(
		[]contracts.File{
			{
				Path: "contracts.toml",
				Bytes: []byte(
					`version = 1
[[functions]]
symbol = "example.com/resourceuse.finish"
closes = [0]
`,
				),
			},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	result := runResourceUsedAfterClose(t, input, set)
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != 1 {
		t.Fatalf("contract resource-used-after-close result = %#v", result)
	}
	diagnostic := result.Files[0].Diagnostics[0]
	wantStart := strings.LastIndex(input, "value.Read(nil)")
	if diagnostic.RuleID != "resource-used-after-close" ||
		diagnostic.Range.Start != wantStart ||
		diagnostic.Range.End != wantStart + len("value.Read(nil)") {
		t.Fatalf("contract diagnostic = %#v", diagnostic)
	}
}

func TestResourceUsedAfterCloseConsumesGuaranteedReceiverEffects(t *testing.T) {
	t.Parallel()

	input := `package sample

type resource struct{}

func open() (*resource, error) { return &resource{}, nil }
func (*resource) Close() error { return nil }
func (*resource) Read([]byte) (int, error) { return 0, nil }
func (value *resource) Shutdown() error { return value.Close() }
func (value *resource) MaybeShutdown(closeNow bool) error {
	if closeNow { return value.Close() }
	return nil
}

func direct() error {
	value, err := open()
	if err != nil { return err }
	_ = value.Shutdown()
	_, err = value.Read(nil)
	return err
}

func methodExpression() error {
	value, err := open()
	if err != nil { return err }
	_ = (*resource).Shutdown(value)
	_, err = value.Read(nil)
	return err
}

func conditional(closeNow bool) error {
	value, err := open()
	if err != nil { return err }
	_ = value.MaybeShutdown(closeNow)
	_, err = value.Read(nil)
	return err
}
`
	result := runResourceUsedAfterClose(t, input, contracts.Set{})
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != 2 {
		t.Fatalf("receiver effect resource-used-after-close result = %#v", result)
	}
	want := []string{"value.Read(nil)", "value.Read(nil)"}
	searchFrom := 0
	for index, diagnostic := range result.Files[0].Diagnostics {
		relative := strings.Index(input[searchFrom:], want[index])
		if relative < 0 {
			t.Fatalf("missing receiver effect operation %d", index)
		}
		start := searchFrom + relative
		if diagnostic.RuleID != "resource-used-after-close" ||
			diagnostic.Range.Start != start ||
			diagnostic.Range.End != start + len(want[index]) ||
			len(diagnostic.Related) != 1 {
			t.Fatalf("receiver effect diagnostic[%d] = %#v", index, diagnostic)
		}
		searchFrom = start + len(want[index])
	}
}

func TestResourceUsedAfterCloseExcludesSourceProvenNoOpClosers(t *testing.T) {
	t.Parallel()

	input := `package sample

type inertCloser struct { closeErr error }

func (closer *inertCloser) Close() error { return closer.closeErr }
func (*inertCloser) Read() {}
func openInertCloser() *inertCloser { return &inertCloser{} }

type statefulCloser struct { closed bool }

func (closer *statefulCloser) Close() error { closer.closed = true; return nil }
func (*statefulCloser) Read() {}
func openStatefulCloser() *statefulCloser { return &statefulCloser{} }

func inert() {
	closer := openInertCloser()
	_ = closer.Close()
	closer.Read()
}

func stateful() {
	closer := openStatefulCloser()
	_ = closer.Close()
	closer.Read()
}
`
	result := runResourceUsedAfterClose(t, input, contracts.Set{})
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != 1 {
		t.Fatalf("no-op closer use diagnostics = %#v", result)
	}
	start := strings.LastIndex(input, "closer.Read()")
	diagnostic := result.Files[0].Diagnostics[0]
	if diagnostic.Range.Start != start || diagnostic.Range.End != start + len("closer.Read()") {
		t.Fatalf("stateful closer diagnostic = %#v", diagnostic)
	}
}

func TestResourceUsedAfterCloseRequiresNurseryOrExplicitEnablement(t *testing.T) {
	t.Parallel()

	input := `package sample

type readCloser interface {
	Close() error
	Read([]byte) (int, error)
}

type contractReader struct { closed bool }

func open() readCloser { return &contractReader{} }
func (reader *contractReader) Close() error { reader.closed = true; return nil }
func (reader *contractReader) Read([]byte) (int, error) {
	if reader.closed { return 0, nil }
	return 1, nil
}

func verifyClosedState() {
	reader := open()
	_ = reader.Close()
	_, _ = reader.Read(nil)
}
`
	tests := []struct {
		name string
		configuration string
		wantDiagnostics int
	}{
		{name: "default", configuration: "version = 1\n"},
		{
			name: "recommended",
			configuration: "version = 1\n[lint]\nprofile = \"recommended\"\n",
		},
		{name: "strict", configuration: "version = 1\n[lint]\nprofile = \"strict\"\n"},
		{name: "pedantic", configuration: "version = 1\n[lint]\nprofile = \"pedantic\"\n"},
		{
			name: "nursery",
			configuration: "version = 1\n[lint]\npresets = [\"nursery\"]\n" +
				"[lint.rules]\nself-assignment = \"warn\"\n",
			wantDiagnostics: 1,
		},
		{
			name: "explicit",
			configuration: "version = 1\n[lint]\npresets = []\n" +
				"[lint.rules]\nresource-used-after-close = \"warn\"\n",
			wantDiagnostics: 1,
		},
	}
	for _, test := range tests {
		t.Run(
			test.name,
			func(t *testing.T) {
				t.Parallel()
				result := runResourceUsedAfterClosePolicy(
					t,
					input,
					test.configuration,
				)
				if len(result.Files) != 1 {
					t.Fatalf(
						"%s profile files = %d, want 1",
						test.name,
						len(result.Files),
					)
				}
				if got := len(result.Files[0].Diagnostics);
					got != test.wantDiagnostics {
					t.Fatalf(
						"%s profile diagnostics = %d, want %d",
						test.name,
						got,
						test.wantDiagnostics,
					)
				}
			},
		)
	}
}

func TestResourceUsedAfterCloseStopsTrackingAfterProjectTransfer(t *testing.T) {
	t.Parallel()

	input := `package sample

type resource struct{}

func open() (*resource, error) { return &resource{}, nil }
func (*resource) Close() error { return nil }
func (*resource) Read([]byte) (int, error) { return 0, nil }
func handoff(*resource) {}

func run() error {
	value, err := open()
	if err != nil { return err }
	_ = value.Close()
	handoff(value)
	_, err = value.Read(nil)
	return err
}
`
	set, err := contracts.ParseFiles(
		[]contracts.File{
			{
				Path: "contracts.toml",
				Bytes: []byte(
					`version = 1
[[functions]]
symbol = "example.com/resourceuse.handoff"
takes-ownership = [0]
`,
				),
			},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	result := runResourceUsedAfterClose(t, input, set)
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != 0 {
		t.Fatalf("transferred resource-used-after-close result = %#v", result)
	}
}

func TestResourceUsedAfterCloseMetadataAndEligibility(t *testing.T) {
	t.Parallel()

	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	metadata, found := registry.Metadata("resource-used-after-close")
	if !found ||
		metadata.DefaultSeverity != rules.SeverityWarn ||
		!reflect.DeepEqual(metadata.Presets, []rules.Preset{rules.PresetNursery}) ||
		metadata.Requirement != rules.RequireControlFlow ||
		!metadata.RequiresEffectFacts ||
		len(metadata.NodeInterests) != 0 ||
		metadata.RunOnGenerated ||
		metadata.RunDespiteTypeErrors ||
		len(metadata.Fixes) != 0 ||
		metadata.MinimumGoVersion != "1.25" {
		t.Fatalf("resource-used-after-close metadata = %#v, found = %v", metadata, found)
	}

	suppressed := runResourceUsedAfterClose(
		t,
		`package sample
type resource struct{}
func open() (*resource, error) { return &resource{}, nil }
func (*resource) Close() error { return nil }
func (*resource) Read([]byte) (int, error) { return 0, nil }
func run() error {
	value, err := open()
	if err != nil { return err }
	_ = value.Close()
	//glippy:ignore resource-used-after-close -- compatibility probe
	_, err = value.Read(nil)
	return err
}
`,
		contracts.Set{},
	)
	if len(suppressed.Files) != 1 ||
		len(suppressed.Files[0].Diagnostics) != 0 ||
		len(suppressed.Files[0].Suppressed) != 1 {
		t.Fatalf("suppressed resource-used-after-close result = %#v", suppressed)
	}

	for name, input := range
		map[string]string{
			"generated": `// Code generated by test. DO NOT EDIT.
package sample
type resource struct{}
func open() (*resource, error) { return &resource{}, nil }
func (*resource) Close() error { return nil }
func (*resource) Read([]byte) (int, error) { return 0, nil }
func run() { value, _ := open(); _ = value.Close(); _, _ = value.Read(nil) }
`,
			"type-error": `package sample
type resource struct{}
func open() (*resource, error) { return &resource{}, nil }
func (*resource) Close() error { return nil }
func (*resource) Read([]byte) (int, error) { return 0, nil }
func run() { value, _ := open(); missing(); _ = value.Close(); _, _ = value.Read(nil) }
`,
		} {
		result := runResourceUsedAfterClose(t, input, contracts.Set{})
		if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != 0 {
			t.Fatalf("%s resource-used-after-close result = %#v", name, result)
		}
		if name == "type-error" && len(result.LoadDiagnostics) == 0 {
			t.Fatalf("type-error result has no load diagnostics: %#v", result)
		}
	}

	older, err := registry.ResolveOptions(
		rules.ResolveOptions{
			Presets: []rules.Preset{},
			Overrides: map[string]rules.Severity{
				"resource-used-after-close": rules.SeverityWarn,
			},
			SourceGoVersion: "go1.24",
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(older) != 0 {
		t.Fatalf("go1.24 resource-used-after-close selection = %#v", older)
	}
}

func BenchmarkResourceUsedAfterClosePackageAnalysis(b *testing.B) {
	root := b.TempDir()
	writeFixture(
		b,
		filepath.Join(root, "go.mod"),
		"module example.com/resourceusebenchmark\n\ngo 1.25.0\n",
	)
	var input strings.Builder
	input.WriteString(
		"package sample\ntype resource struct{}\nfunc open() (*resource, error) { return &resource{}, nil }\nfunc (*resource) Close() error { return nil }\nfunc (*resource) Read([]byte) (int, error) { return 0, nil }\n",
	)
	for index := range 100 {
		fmt.Fprintf(
			&input,
			"func run%d() error { value, err := open(); if err != nil { return err }; _ = value.Close(); _, err = value.Read(nil); return err }\n",
			index,
		)
	}
	writeFixture(b, filepath.Join(root, "sample.go"), input.String())
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		b.Fatal(err)
	}
	benchmarkPackageRuns(
		b,
		registry,
		analysis.RunOptions{
			Presets: []rules.Preset{},
			Overrides: map[string]rules.Severity{
				"resource-used-after-close": rules.SeverityWarn,
			},
			SourceGoVersion: "go1.25",
		},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"."},
			ModuleMode: analysis.ModuleReadonly,
		},
		100,
	)
}

func runResourceUsedAfterClose(
	t testing.TB,
	input string,
	contractSet contracts.Set,
) analysis.PackageResult {
	t.Helper()
	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/resourceuse\n\ngo 1.25.0\n",
	)
	writeFixture(t, filepath.Join(root, "sample.go"), input)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	result, err := runFixturePackages(
		context.Background(),
		registry,
		analysis.RunOptions{
			Presets: []rules.Preset{},
			Overrides: map[string]rules.Severity{
				"resource-used-after-close": rules.SeverityWarn,
			},
			SourceGoVersion: "go1.25",
		},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"."},
			ModuleMode: analysis.ModuleReadonly,
			Contracts: contractSet,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func runResourceUsedAfterClosePolicy(
	t testing.TB,
	input string,
	configuration string,
) analysis.PackageResult {
	t.Helper()
	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/resourceusepolicy\n\ngo 1.25.0\n",
	)
	writeFixture(t, filepath.Join(root, "sample.go"), input)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	configured, err := config.Parse(
		filepath.Join(root, ".glippy.toml"),
		[]byte(configuration),
		config.ParseOptions{
			KnownRules: registry.IDs(),
			RuleOptions: registry.OptionSchemas(),
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	result, err := runFixturePackages(
		context.Background(),
		registry,
		analysis.RunOptions{
			Profile: configured.Lint.Profile,
			ProfileRules: configured.Lint.ProfileRules,
			Presets: configured.Lint.Presets,
			Overrides: configured.Lint.Rules,
			SourceGoVersion: "go1.25",
		},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"."},
			ModuleMode: analysis.ModuleReadonly,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func TestResourceUsedAfterCloseTracksInitializedLocalDeclarations(t *testing.T) {
	t.Parallel()

	input := `package sample

type resource struct{}

func open() (*resource, error) { return &resource{}, nil }
func (*resource) Close() error { return nil }
func (*resource) Read([]byte) (int, error) { return 0, nil }

func use() error {
	var value, err = open()
	if err != nil { return err }
	_ = value.Close()
	_, err = value.Read(nil)
	return err
}
`
	result := runResourceUsedAfterClose(t, input, contracts.Set{})
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != 1 {
		t.Fatalf("initialized declaration result = %#v", result)
	}
	diagnostic := result.Files[0].Diagnostics[0]
	operation := "value.Read(nil)"
	start := strings.Index(input, operation)
	if diagnostic.RuleID != "resource-used-after-close" ||
		diagnostic.Range.Start != start ||
		diagnostic.Range.End != start + len(operation) {
		t.Fatalf("initialized declaration diagnostic = %#v", diagnostic)
	}
}

func TestResourceUsedAfterCloseAliasesReceiverCopies(t *testing.T) {
	t.Parallel()

	input := `package sample

type pool struct{}

func (*pool) Close() error { return nil }

type Client struct {
	pool *pool
	pools []*pool
	timeout int
	fd int
}

func open() (*Client, error) { return &Client{pool: &pool{}}, nil }
func (c *Client) Close() error { return c.pool.Close() }
func (c *Client) Read([]byte) (int, error) { return 0, nil }

func (c *Client) WithTimeout(timeout int) (*Client, error) {
	peer := *c
	peer.timeout = timeout
	return &peer, nil
}

func (c Client) WithFreshPool() *Client {
	peer := c
	peer.pool = &pool{}
	return &peer
}

func (c *Client) Adopt(other *Client) *Client {
	peer := *other
	return &peer
}

func closeOriginal() {
	original, err := open()
	if err != nil { return }
	copied, _ := original.WithTimeout(5)
	_ = original.Close()
	_, _ = copied.Read(nil)
}

func closeCopy() {
	source, err := open()
	if err != nil { return }
	derived, _ := source.WithTimeout(5)
	_ = derived.Close()
	_, _ = source.Read(nil)
	_ = source.Close()
}

func copyOfCopy() {
	first, err := open()
	if err != nil { return }
	second, _ := first.WithTimeout(1)
	third, _ := second.WithTimeout(2)
	_ = first.Close()
	_, _ = third.Read(nil)
}

func viaExpression() {
	base, err := open()
	if err != nil { return }
	expressed, _ := (*Client).WithTimeout(base, 5)
	_ = base.Close()
	_, _ = expressed.Read(nil)
}

func copyAfterClose() {
	shut, err := open()
	if err != nil { return }
	_ = shut.Close()
	late, _ := shut.WithTimeout(5)
	_, _ = late.Read(nil)
}

func freshPool() {
	owner, err := open()
	if err != nil { return }
	fresh := owner.WithFreshPool()
	_ = owner.Close()
	_, _ = fresh.Read(nil)
	other, err := open()
	if err != nil { return }
	replaced := other.WithFreshPool()
	_ = replaced.Close()
	_, _ = other.Read(nil)
}

func adopted() {
	holder, err := open()
	if err != nil { return }
	donor, err := open()
	if err != nil { return }
	adopted := holder.Adopt(donor)
	_ = holder.Close()
	_, _ = adopted.Read(nil)
}

func useBeforeClose() {
	early, err := open()
	if err != nil { return }
	view, _ := early.WithTimeout(5)
	_, _ = view.Read(nil)
	_, _ = early.Read(nil)
	_ = early.Close()
}

func reassignedReceiver() {
	moved, err := open()
	if err != nil { return }
	kept, _ := moved.WithTimeout(5)
	moved, err = open()
	if err != nil { return }
	_ = moved.Close()
	_, _ = kept.Read(nil)
}

func reassignedCopy() {
	stays, err := open()
	if err != nil { return }
	swapped, _ := stays.WithTimeout(5)
	swapped, err = open()
	if err != nil { return }
	_ = stays.Close()
	_, _ = swapped.Read(nil)
}

func copiedOnOnePath(left bool) {
	root, err := open()
	if err != nil { return }
	var maybe *Client
	if left {
		maybe, _ = root.WithTimeout(5)
	} else {
		maybe, _ = open()
	}
	_ = root.Close()
	_, _ = maybe.Read(nil)
}

func closedOnOnePath(left bool) {
	branch, err := open()
	if err != nil { return }
	twin, _ := branch.WithTimeout(5)
	if left { _ = branch.Close() }
	_, _ = twin.Read(nil)
}

func (c *Client) Split() (*Client, *Client) {
	peer := *c
	return &Client{pool: &pool{}}, &peer
}

func splitReceiver() {
	whole, err := open()
	if err != nil { return }
	var half *Client
	whole, half = whole.Split()
	_ = whole.Close()
	_, _ = half.Read(nil)
}

func lend(*Client) {}

func unknownReceiver(left bool) {
	mixed, err := open()
	if err != nil { return }
	if left { lend(mixed) }
	echo, _ := mixed.WithTimeout(5)
	_ = mixed.Close()
	_, _ = echo.Read(nil)
}

func multipleCalls() {
	pair, err := open()
	if err != nil { return }
	mirror, _ := pair.WithTimeout(5)
	_, _ = pair.Close(), pair.Close()
	_, _ = mirror.Read(nil)
}

func escapedCopy(sink func(*Client)) {
	parent, err := open()
	if err != nil { return }
	child, _ := parent.WithTimeout(5)
	go sink(child)
	_ = parent.Close()
	_, _ = child.Read(nil)
}

func copyFieldWrite() {
	alpha, err := open()
	if err != nil { return }
	beta, _ := alpha.WithTimeout(5)
	beta.pool = &pool{}
	_ = alpha.Close()
	_, _ = beta.Read(nil)
}

func receiverFieldWrite() {
	gamma, err := open()
	if err != nil { return }
	delta, _ := gamma.WithTimeout(5)
	gamma.pool = &pool{}
	_ = delta.Close()
	_, _ = gamma.Read(nil)
}

func indexWrite() {
	ayin, err := open()
	if err != nil { return }
	pe, _ := ayin.WithTimeout(5)
	pe.pools[0] = &pool{}
	_ = ayin.Close()
	_, _ = pe.Read(nil)
}

func rangeFieldWrite(pools []*pool) {
	he, err := open()
	if err != nil { return }
	vav, _ := he.WithTimeout(5)
	for _, vav.pool = range pools {}
	_ = he.Close()
	_, _ = vav.Read(nil)
}

func rangeKeyWrite() {
	samekh, err := open()
	if err != nil { return }
	ayin2, _ := samekh.WithTimeout(5)
	for ayin2.fd = range 3 {}
	_ = samekh.Close()
	_, _ = ayin2.Read(nil)
}

func rangeRebind(clients []*Client) {
	zayin, err := open()
	if err != nil { return }
	het, _ := zayin.WithTimeout(5)
	for _, het = range clients {}
	_ = zayin.Close()
	_, _ = het.Read(nil)
}

func handleIncrement() {
	tet, err := open()
	if err != nil { return }
	yod, _ := tet.WithTimeout(5)
	yod.fd++
	_ = tet.Close()
	_, _ = yod.Read(nil)
}

func handleDecrement() {
	kaf, err := open()
	if err != nil { return }
	lamed, _ := kaf.WithTimeout(5)
	kaf.fd--
	_ = lamed.Close()
	_, _ = kaf.Read(nil)
}

func starWrite(other *Client) {
	epsilon, err := open()
	if err != nil { return }
	zeta, _ := epsilon.WithTimeout(5)
	*zeta = *other
	_ = epsilon.Close()
	_, _ = zeta.Read(nil)
}

func addressTaken() {
	eta, err := open()
	if err != nil { return }
	theta, _ := eta.WithTimeout(5)
	_ = eta.Close()
	_, _ = theta.Read(nil)
	pointer := &theta
	_ = pointer
}

func closureWrite() {
	iota, err := open()
	if err != nil { return }
	kappa, _ := iota.WithTimeout(5)
	rebuild := func() { kappa.pool = &pool{} }
	rebuild()
	_ = iota.Close()
	_, _ = kappa.Read(nil)
}

var refresh func()

func renew(client *Client) { client.pool = &pool{} }

func earlyClosure() {
	resh, err := open()
	if err != nil { return }
	var shin *Client
	refresh = func() { renew(shin) }
	shin, _ = resh.WithTimeout(5)
	refresh()
	_ = resh.Close()
	_, _ = shin.Read(nil)
}

func untrackedReceiver(left bool) {
	var lambda *Client
	if left { lambda, _ = open() }
	mu, _ := lambda.WithTimeout(5)
	_ = mu.Close()
	_, _ = mu.Read(nil)
}

func shut(client *Client) { _ = client.Close() }

func helperClosesCopy() {
	nu, err := open()
	if err != nil { return }
	xi, _ := nu.WithTimeout(5)
	shut(xi)
	_, _ = nu.Read(nil)
}

func deferredCopyClose() {
	omicron, err := open()
	if err != nil { return }
	pi, _ := omicron.WithTimeout(5)
	defer pi.Close()
	_, _ = omicron.Read(nil)
}

func loopCopies() {
	rho, err := open()
	if err != nil { return }
	for index := range 3 {
		sigma, _ := rho.WithTimeout(index)
		_, _ = sigma.Read(nil)
	}
	_ = rho.Close()
}

func varForm() {
	tau, err := open()
	if err != nil { return }
	var upsilon, _ = tau.WithTimeout(5)
	_ = tau.Close()
	_, _ = upsilon.Read(nil)
}

func errorResult() {
	phi, err := open()
	if err != nil { return }
	chi, err := phi.WithTimeout(5)
	if err != nil { return }
	_ = phi.Close()
	_, _ = chi.Read(nil)
}

func eitherClose(left bool) {
	psi, err := open()
	if err != nil { return }
	omega, _ := psi.WithTimeout(5)
	if left { _ = omega.Close() } else { _ = psi.Close() }
	_, _ = omega.Read(nil)
}

func reacquiredCopy() {
	alef, err := open()
	if err != nil { return }
	bet, _ := alef.WithTimeout(1)
	bet, _ = alef.WithTimeout(2)
	_ = alef.Close()
	_, _ = bet.Read(nil)
}
`
	result := runResourceUsedAfterClose(t, input, contracts.Set{})
	want := []struct {
		operation string
		close string
	}{
		{operation: "copied.Read(nil)", close: "original.Close()"},
		{operation: "source.Read(nil)", close: "derived.Close()"},
		{operation: "third.Read(nil)", close: "first.Close()"},
		{operation: "expressed.Read(nil)", close: "base.Close()"},
		{operation: "late.Read(nil)", close: "shut.Close()"},
		{operation: "mu.Read(nil)", close: "mu.Close()"},
		{operation: "nu.Read(nil)", close: "shut(xi)"},
		{operation: "upsilon.Read(nil)", close: "tau.Close()"},
		{operation: "chi.Read(nil)", close: "phi.Close()"},
		{operation: "omega.Read(nil)", close: ""},
		{operation: "bet.Read(nil)", close: "alef.Close()"},
	}
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != len(want) {
		t.Fatalf("receiver copy resource-used-after-close result = %#v", result)
	}
	for index, expected := range want {
		diagnostic := result.Files[0].Diagnostics[index]
		start := strings.Index(input, expected.operation)
		if diagnostic.RuleID != "resource-used-after-close" ||
			diagnostic.Range.Start != start ||
			diagnostic.Range.End != start + len(expected.operation) {
			t.Fatalf(
				"diagnostic[%d] = %#v, want %q",
				index,
				diagnostic,
				expected.operation,
			)
		}
		if expected.close == "" {
			if len(diagnostic.Related) != 0 {
				t.Fatalf("diagnostic[%d] related = %#v", index, diagnostic.Related)
			}
			continue
		}
		closeStart := strings.LastIndex(input[:start], expected.close)
		if len(diagnostic.Related) != 1 ||
			diagnostic.Related[0].Range.Start != closeStart ||
			diagnostic.Related[0].Range.End != closeStart + len(expected.close) {
			t.Fatalf(
				"diagnostic[%d] related = %#v, want %q",
				index,
				diagnostic.Related,
				expected.close,
			)
		}
	}
}

// TestResourceUsedAfterCloseReadsShortCircuitClosesAsConditional covers a
// close on the right of && or || in one control-flow node, which runs
// only when the left operand does not decide the result, so a later
// operation may meet an open resource and is not reported. A close on the
// left, or one behind the resource's own nil guard, still closes it, and
// a conditional close leaves an already closed resource closed. Only
// unconditional closes are named as the related close.
func TestResourceUsedAfterCloseReadsShortCircuitClosesAsConditional(t *testing.T) {
	t.Parallel()

	input := `package sample

type resource struct{}

func open() (*resource, error) { return &resource{}, nil }
func (*resource) Close() error { return nil }
func (*resource) Read([]byte) (int, error) { return 0, nil }
func (r *resource) Shutdown() bool { return r.Close() == nil }
func closeResource(r *resource) bool { return r.Close() == nil }
func use(bool) {}

func andClose(flag bool) error {
	andValue, err := open()
	if err != nil { return err }
	_ = flag && andValue.Close() == nil
	_, err = andValue.Read(nil)
	return err
}

func orClose(flag bool) error {
	orValue, err := open()
	if err != nil { return err }
	_ = flag || orValue.Close() == nil
	_, err = orValue.Read(nil)
	return err
}

func argumentClose(flag bool) error {
	argumentValue, err := open()
	if err != nil { return err }
	use(flag && argumentValue.Close() == nil)
	_, err = argumentValue.Read(nil)
	return err
}

func conditionClose(flag bool) error {
	conditionValue, err := open()
	if err != nil { return err }
	if flag && conditionValue.Close() == nil {
		_, err = conditionValue.Read(nil)
	}
	return err
}

func helperClose(flag bool) error {
	helperValue, err := open()
	if err != nil { return err }
	_ = flag && closeResource(helperValue)
	_, err = helperValue.Read(nil)
	return err
}

func receiverClose(flag bool) error {
	receiverValue, err := open()
	if err != nil { return err }
	_ = flag && receiverValue.Shutdown()
	_, err = receiverValue.Read(nil)
	return err
}

func otherGuard(other *resource) error {
	otherValue, err := open()
	if err != nil { return err }
	_ = other == nil || otherValue.Close() == nil
	_, err = otherValue.Read(nil)
	return err
}

func leftClose(flag bool) error {
	leftValue, err := open()
	if err != nil { return err }
	_ = leftValue.Close() == nil && flag
	_, err = leftValue.Read(nil)
	return err
}

func nilGuardOr() error {
	orGuard, err := open()
	if err != nil { return err }
	_ = orGuard == nil || orGuard.Close() == nil
	_, err = orGuard.Read(nil)
	return err
}

func nilGuardAnd() error {
	andGuard, err := open()
	if err != nil { return err }
	_ = andGuard != nil && andGuard.Close() == nil
	_, err = andGuard.Read(nil)
	return err
}

func closedThenConditional(flag bool) error {
	closedFirst, err := open()
	if err != nil { return err }
	_ = closedFirst.Close()
	_ = flag && closedFirst.Close() == nil
	_, err = closedFirst.Read(nil)
	return err
}

func conditionalThenClosed(flag bool) error {
	closedSecond, err := open()
	if err != nil { return err }
	_ = flag && closedSecond.Close() == nil
	_ = closedSecond.Close()
	_, err = closedSecond.Read(nil)
	return err
}
`
	result := runResourceUsedAfterClose(t, input, contracts.Set{})
	want := []struct {
		operation string
		close string
		occurrence int
	}{
		{operation: "leftValue.Read(nil)", close: "leftValue.Close()"},
		{operation: "orGuard.Read(nil)", close: "orGuard.Close()"},
		{operation: "andGuard.Read(nil)", close: "andGuard.Close()"},
		// The conditional close is never the related one.
		{operation: "closedFirst.Read(nil)", close: "closedFirst.Close()"},
		{operation: "closedSecond.Read(nil)", close: "closedSecond.Close()", occurrence: 1},
	}
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != len(want) {
		t.Fatalf("resource-used-after-close short-circuit result = %#v", result)
	}
	for index, expected := range want {
		diagnostic := result.Files[0].Diagnostics[index]
		start := strings.Index(input, expected.operation)
		closeStart := nthIndex(input, expected.close, expected.occurrence)
		if diagnostic.RuleID != "resource-used-after-close" ||
			diagnostic.Range.Start != start ||
			diagnostic.Range.End != start + len(expected.operation) ||
			len(diagnostic.Related) != 1 ||
			diagnostic.Related[0].Range.Start != closeStart ||
			diagnostic.Related[0].Range.End != closeStart + len(expected.close) {
			t.Fatalf("diagnostic[%d] = %#v", index, diagnostic)
		}
	}
}
