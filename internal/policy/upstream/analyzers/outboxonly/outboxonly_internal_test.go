package outboxonly

import (
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"testing"

	"golang.org/x/tools/go/analysis"
)

func TestPublisherPackageMatchesMajorVersions(t *testing.T) {
	t.Parallel()

	cases := []struct {
		path string
		module string
		subpackage string
		want bool
	}{
		{"github.com/faustbrian/go-kafka", "github.com/faustbrian/go-kafka", "", true},
		{"github.com/faustbrian/go-kafka/v2", "github.com/faustbrian/go-kafka", "", true},
		{"github.com/faustbrian/go-kafka/v10", "github.com/faustbrian/go-kafka", "", true},
		{"github.com/faustbrian/go-kafka/v9", "github.com/faustbrian/go-kafka", "", true},
		{
			"github.com/faustbrian/go-kafka/kafkaservice/v9",
			"github.com/faustbrian/go-kafka",
			"kafkaservice",
			true,
		},
		{"github.com/faustbrian/go-kafka/v1", "github.com/faustbrian/go-kafka", "", false},
		{"github.com/faustbrian/go-kafka/v0", "github.com/faustbrian/go-kafka", "", false},
		{"github.com/faustbrian/go-kafka/v", "github.com/faustbrian/go-kafka", "", false},
		{"github.com/faustbrian/go-kafka/v2b", "github.com/faustbrian/go-kafka", "", false},
		{
			"github.com/faustbrian/go-kafka/kafkaservice",
			"github.com/faustbrian/go-kafka",
			"",
			false,
		},
		{
			"github.com/faustbrian/go-kafkaextra",
			"github.com/faustbrian/go-kafka",
			"",
			false,
		},
		{
			"github.com/faustbrian/go-kafka/adapters/service",
			"github.com/faustbrian/go-kafka",
			"",
			false,
		},
		{
			"github.com/faustbrian/go-kafka/adapters/service",
			"github.com/faustbrian/go-kafka/adapters/service",
			"",
			true,
		},
		{
			"github.com/faustbrian/go-kafka/adapters/service/v3",
			"github.com/faustbrian/go-kafka/adapters/service",
			"",
			true,
		},
		{
			"github.com/faustbrian/go-kafka/v2/kafkaservice",
			"github.com/faustbrian/go-kafka",
			"kafkaservice",
			true,
		},
		{
			"github.com/faustbrian/go-kafka/kafkaservice/v2",
			"github.com/faustbrian/go-kafka",
			"kafkaservice",
			true,
		},
		{
			"github.com/faustbrian/go-kafka/kafkaservice/v1",
			"github.com/faustbrian/go-kafka",
			"kafkaservice",
			false,
		},
		{
			"github.com/faustbrian/go-kafka/other/v2",
			"github.com/faustbrian/go-kafka",
			"kafkaservice",
			false,
		},
		{"github.com/twmb/franz-go/pkg/kgo", "github.com/twmb/franz-go", "pkg/kgo", true},
		{
			"github.com/twmb/franz-go/v2/pkg/kgo",
			"github.com/twmb/franz-go",
			"pkg/kgo",
			true,
		},
		{"github.com/twmb/franz-go", "github.com/twmb/franz-go", "pkg/kgo", false},
		{"github.com/twmb/franz-go/pkg/kadm", "github.com/twmb/franz-go", "pkg/kgo", false},
	}
	for _, test := range cases {
		if got := publisherPackage(test.path, test.module, test.subpackage);
			got != test.want {
			t.Errorf(
				"publisherPackage(%q, %q, %q) = %t, want %t",
				test.path,
				test.module,
				test.subpackage,
				got,
				test.want,
			)
		}
	}
}

func TestAnalyzerChecksFilesAfterTestFiles(t *testing.T) {
	t.Parallel()

	fset := token.NewFileSet()
	parse := func(name, text string) *ast.File {
		file, err := parser.ParseFile(fset, name, text, 0)
		if err != nil {
			t.Fatalf("ParseFile(%s) error = %v", name, err)
		}
		return file
	}
	broker, err := (&types.Config{}).Check(
		"github.com/faustbrian/go-kafka",
		fset,
		[]*ast.File{
			parse(
				"kafka.go",
				"package kafka\ntype Producer struct{}\nfunc (*Producer) Publish() error { return nil }\n",
			),
		},
		nil,
	)
	if err != nil {
		t.Fatalf("Check(broker) error = %v", err)
	}
	files := []*ast.File{
		parse("a_test.go", "package app\n"),
		parse(
			"b.go",
			"package app\nimport kafka \"github.com/faustbrian/go-kafka\"\n" +
				"func Send(producer *kafka.Producer) error { return producer.Publish() }\n",
		),
	}
	info := &types.Info{Uses: make(map[*ast.Ident]types.Object)}
	importer := importerFunc(
		func(string) (*types.Package, error) {
			return broker, nil
		},
	)
	pkg, err := (&types.Config{Importer: importer}).Check("app", fset, files, info)
	if err != nil {
		t.Fatalf("Check(app) error = %v", err)
	}
	reported := 0
	pass := &analysis.Pass{
		Fset: fset,
		Files: files,
		Pkg: pkg,
		TypesInfo: info,
		Report: func(analysis.Diagnostic) {
			reported++
		},
	}
	if _, err := Analyzer.Run(pass); err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if reported != 1 {
		t.Fatalf("reported = %d, want 1 from the file after the test file", reported)
	}
}

type importerFunc func(string) (*types.Package, error)

func (function importerFunc) Import(path string) (*types.Package, error) {
	return function(path)
}
