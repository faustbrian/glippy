package rules_test

import (
	"context"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/contracts"
	"github.com/faustbrian/glippy/internal/rules"
)

const mayLeaveNilContractApp = `package app

func decode(data []byte, v any) error { return nil }

func run(data []byte) {
	fields := map[string]int{}
	if decode(data, &fields) != nil {
		return
	}
	fields["k"] = 1
}
`

// TestNilFlowHonorsMayLeaveNilContract checks that a project contract
// declaring may-leave-nil on the project's own decoder makes nil-flow report
// the write into the map it decoded, which it leaves alone without one
// (DEVELOP-7742).
func TestNilFlowHonorsMayLeaveNilContract(t *testing.T) {
	t.Parallel()

	contract := "version = 1\n[[functions]]\nsymbol = \"example.com/app.decode\"\n" +
		"may-leave-nil = [1]\n"
	for _, test := range
		[]struct {
			contract string
			want int
		}{{"", 0}, {contract, 1}} {
		root := t.TempDir()
		writeN16Files(
			t,
			root,
			map[string]string{
				"go.mod": "module example.com/app\n\ngo 1.26.0\n",
				"app.go": mayLeaveNilContractApp,
			},
		)
		registry, err := rules.NewRegistry(rules.NewNilFlowRule())
		if err != nil {
			t.Fatal(err)
		}
		var contractSet contracts.Set
		if test.contract != "" {
			contractSet, err = contracts.ParseFiles(
				[]contracts.File{
					{Path: "contracts.toml", Bytes: []byte(test.contract)},
				},
			)
			if err != nil {
				t.Fatal(err)
			}
		}
		result, err := analysis.RunPackages(
			context.Background(),
			registry,
			analysis.RunOptions{Presets: []rules.Preset{rules.PresetNursery}},
			analysis.PackageLoadOptions{
				Dir: root,
				Patterns: []string{"."},
				Contracts: contractSet,
			},
		)
		if err != nil {
			t.Fatal(err)
		}
		count := 0
		for _, file := range result.Files {
			count += len(file.Diagnostics)
		}
		if count != test.want {
			t.Errorf(
				"contract %q: diagnostics = %d, want %d",
				test.contract,
				count,
				test.want,
			)
		}
	}
}
