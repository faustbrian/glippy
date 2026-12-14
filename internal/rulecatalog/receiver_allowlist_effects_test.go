package rulecatalog_test

import (
	"context"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

// TestResourceRulesFollowReceiversClosedUnderAnotherName covers methods that
// close their receiver through a method value or an interface copy. Their
// callers hand the resource off rather than leak it or use it after close,
// while a read-only method stays a borrow and a direct close still ends it.
func TestResourceRulesFollowReceiversClosedUnderAnotherName(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/receivers\n\ngo 1.26.0\n",
	)
	writeFixture(
		t,
		filepath.Join(root, "helper", "helper.go"),
		`package helper

import (
	"context"
	"io"
	"sync"
)

type Resource struct {
	count int
	quit chan struct{}
}

func Open() (*Resource, error) { return &Resource{}, nil }
func (*Resource) Close() error { return nil }
func (value *Resource) Read() (int, error) { return value.count, nil }
func (value *Resource) Shutdown() error { return value.Close() }
func (value *Resource) Count() int { return value.count }
func (value *Resource) Stop() { close(value.quit) }
func (value *Resource) StopOn(ctx context.Context) { context.AfterFunc(ctx, value.Stop) }
func (value *Resource) Owns(active *Resource) bool {
	switch active {
	case value:
		return true
	}
	return false
}
func (*Resource) check() error { return nil }
func (value *Resource) Validate(run func(func() error) error) error { return run(value.check) }
func (value *Resource) ShutdownViaMethodValue() error {
	closeIt := value.Close
	return closeIt()
}
var parked = make(chan *Resource, 1)

// Park hands a resource to a pool that closes it later.
func Park(resource *Resource) { parked <- resource }

type Service struct{ stopOnce sync.Once }

func NewService() (*Service, error) { return &Service{}, nil }
func (*Service) cancel() {}
func (*Service) Close() error { return nil }
func (service *Service) Read() (int, error) { return 0, nil }
func (service *Service) Stop() error {
	service.stopOnce.Do(service.cancel)
	return service.Close()
}

func (value *Resource) ShutdownViaInterface() error {
	var closer io.Closer = value
	return closer.Close()
}
`,
	)
	path := filepath.Join(root, "sample.go")
	sample := `package sample

import (
	"context"
	"testing"

	"example.com/receivers/helper"
)

func startService(t *testing.T) *helper.Service {
	service, _ := helper.NewService()
	t.Cleanup(func() { _ = service.Stop() })
	return service
}

func useService(t *testing.T) error {
	service := startService(t)
	_, err := service.Read()
	return err
}

func openParked(t *testing.T) *helper.Resource {
	resource, _ := helper.Open()
	t.Cleanup(func() { helper.Park(resource) })
	return resource
}

func useParked(t *testing.T) int {
	resource := openParked(t)
	return resource.Count()
}

func readAfterStop() error {
	service, err := helper.NewService()
	if err != nil { return err }
	_ = service.Stop()
	_, err = service.Read() // want resource-used-after-close
	return err
}

func shutdown() error {
	value, err := helper.Open()
	if err != nil { return err }
	return value.Shutdown()
}

func owned() bool {
	value, err := helper.Open() // want resource-not-closed
	if err != nil { return false }
	return value.Owns(nil)
}

func validated(run func(func() error) error) error {
	value, err := helper.Open() // want resource-not-closed
	if err != nil { return err }
	return value.Validate(run)
}

func stoppedOn(ctx context.Context) error {
	value, err := helper.Open() // want resource-not-closed
	if err != nil { return err }
	value.StopOn(ctx)
	return nil
}

func counted() int {
	value, err := helper.Open() // want resource-not-closed
	if err != nil { return 0 }
	return value.Count()
}

func shutdownViaMethodValue() error {
	value, err := helper.Open()
	if err != nil { return err }
	return value.ShutdownViaMethodValue()
}

func shutdownViaInterface() error {
	value, err := helper.Open()
	if err != nil { return err }
	return value.ShutdownViaInterface()
}

func readAfterShutdown() error {
	value, err := helper.Open()
	if err != nil { return err }
	_ = value.Shutdown()
	_, err = value.Read() // want resource-used-after-close
	return err
}

func readAfterMethodValue() error {
	value, err := helper.Open()
	if err != nil { return err }
	_ = value.ShutdownViaMethodValue()
	_, err = value.Read()
	return err
}

func readAfterInterface() error {
	value, err := helper.Open()
	if err != nil { return err }
	_ = value.ShutdownViaInterface()
	_, err = value.Read()
	return err
}
`
	writeFixture(t, path, sample)
	want := make(map[string][]int)
	for index, line := range strings.Split(sample, "\n") {
		if _, rule, found := strings.Cut(line, "// want "); found {
			want[rule] = append(want[rule], index + 1)
		}
	}

	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	overrides := make(map[string]rules.Severity)
	for rule := range want {
		overrides[rule] = rules.SeverityWarn
	}
	result, err := runFixturePackages(
		context.Background(),
		registry,
		analysis.RunOptions{
			Presets: []rules.Preset{},
			Overrides: overrides,
			SourceGoVersion: "go1.26",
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
	if len(result.Files) != 1 || result.Files[0].Path != path {
		t.Fatalf("receiver source ownership = %#v", result.Files)
	}
	physical, found := result.Sources.Lookup(path)
	if !found {
		t.Fatal("analyzed source is missing")
	}
	got := make(map[string][]int)
	for _, diagnostic := range result.Files[0].Diagnostics {
		position, valid := physical.Position(diagnostic.Range.Start)
		if !valid {
			t.Fatalf("diagnostic has invalid range: %#v", diagnostic)
		}
		got[diagnostic.RuleID] = append(got[diagnostic.RuleID], position.Line)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("receiver diagnostics = %#v, want %#v", got, want)
	}
}
