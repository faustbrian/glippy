package rulecatalog_test

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

const mapOrderHashPackageInput = `package sample

import (
	"bytes"
	"crypto/sha256"
)

type state struct{ log bytes.Buffer }

func (*state) rebuild() {}

var (
	shared bytes.Buffer
	later bytes.Buffer
	held state
	plain bytes.Buffer
	cleared bytes.Buffer
	replaced bytes.Buffer
	whole state
	method state
	grown bytes.Buffer
	appended []byte
	early bytes.Buffer
)

var w = &shared

func build(m map[string]string) {
	for k := range m {
		shared.WriteString(k)
	}
	_ = sha256.Sum256(shared.Bytes())
	for k := range m {
		later.WriteString(k)
	}
	_ = sha256.Sum256(later.Bytes())
	for k := range m {
		held.log.WriteString(k)
	}
	_ = sha256.Sum256(held.log.Bytes())
	for k := range m {
		plain.WriteString(k)
	}
	_ = sha256.Sum256(plain.Bytes())
	for k := range m {
		cleared.WriteString(k)
	}
	_ = sha256.Sum256(cleared.Bytes())
	for k := range m {
		replaced.WriteString(k)
	}
	_ = sha256.Sum256(replaced.Bytes())
	for k := range m {
		whole.log.WriteString(k)
	}
	_ = sha256.Sum256(whole.log.Bytes())
	for k := range m {
		method.log.WriteString(k)
	}
	_ = sha256.Sum256(method.log.Bytes())
	for k := range m {
		grown.WriteString(k)
	}
	_ = sha256.Sum256(grown.Bytes())
	for k := range m {
		appended = append(appended, k...)
	}
	_ = sha256.Sum256(appended)
	early.Reset()
	for k := range m {
		early.WriteString(k)
	}
	_ = sha256.Sum256(early.Bytes())
	var local bytes.Buffer
	for k := range m {
		local.WriteString(k)
	}
	_ = sha256.Sum256(local.Bytes())
}
`

const mapOrderHashPackageOther = `package sample

import (
	"bytes"
	"fmt"
)

var pointer *bytes.Buffer

func keep() {
	pointer = &later
	_ = &held
	fmt.Fprint(&plain, "header")
	var local bytes.Buffer
	_ = &local
}

func normalize() {
	cleared.Reset()
}

func replace() {
	replaced = bytes.Buffer{}
	whole = state{}
}

func touch() {
	method.rebuild()
}

func refill() {
	grown.WriteString("tail")
	appended = append(appended, 0)
}
`

func TestMapOrderHashSkipsPackageSinksAliasedElsewhere(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/maporderpackage\n\ngo 1.25.0\n",
	)
	writeFixture(t, filepath.Join(root, "sample.go"), mapOrderHashPackageInput)
	writeFixture(t, filepath.Join(root, "other.go"), mapOrderHashPackageOther)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	result, err := runFixturePackages(
		context.Background(),
		registry,
		analysis.RunOptions{
			Presets: []rules.Preset{},
			Overrides: map[string]rules.Severity{"map-order-hash": rules.SeverityWarn},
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
	if len(result.LoadDiagnostics) != 0 || len(result.SourceProblems) != 0 {
		t.Fatalf(
			"package load = diagnostics %#v, source problems %#v",
			result.LoadDiagnostics,
			result.SourceProblems,
		)
	}
	built := func(name string) string {
		return "this map range builds " +
			name +
			" in iteration order, and sha256.Sum256 then digests it, so the result differs between runs"
	}
	want := map[string][]string{
		"other.go": nil,
		"sample.go": {
			built("plain"),
			built("grown"),
			built("appended"),
			built("early"),
			built("local"),
		},
	}
	for _, file := range result.Files {
		name := filepath.Base(file.Path)
		var got []string
		for _, diagnostic := range file.Diagnostics {
			got = append(got, diagnostic.Message)
		}
		if len(got) != len(want[name]) {
			t.Fatalf("%s diagnostics = %q, want %q", name, got, want[name])
		}
		for index := range got {
			if got[index] != want[name][index] {
				t.Fatalf(
					"%s diagnostic[%d] = %q, want %q",
					name,
					index,
					got[index],
					want[name][index],
				)
			}
		}
	}
	if len(result.Files) != len(want) {
		t.Fatalf("files = %d, want %d", len(result.Files), len(want))
	}
}
