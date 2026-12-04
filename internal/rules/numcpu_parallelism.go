package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"strings"
)

type numCPUParallelismRule struct{}

// NewNumCPUParallelismRule constructs the rule for runtime.NumCPU results
// that size parallel work.
func NewNumCPUParallelismRule() Rule {
	return numCPUParallelismRule{}
}

// numCPUSizingNameParts are the lowercase destination-name fragments that
// mark a value as a parallelism size.
var numCPUSizingNameParts = []string{
	"concurren",
	"goroutine",
	"parallel",
	"pool",
	"procs",
	"thread",
	"worker",
}

func (numCPUParallelismRule) Metadata() Metadata {
	return Metadata{
		ID: "numcpu-parallelism",
		Summary: "detects runtime.NumCPU results that size worker pools, buffers, loops, or GOMAXPROCS",
		Documentation: "runtime.NumCPU reports the processors visible to the process, not the CPU budget it may use. Since Go 1.25 the runtime sets GOMAXPROCS from the cgroup CPU limit, so in a container limited to two CPUs on a 32-core node runtime.GOMAXPROCS(0) returns 2 while runtime.NumCPU returns 32. Sizing worker counts, buffers, or loops from NumCPU then starts far more parallel work than the process can run, and passing it to runtime.GOMAXPROCS turns off the container-aware default. Effective Go sizes parallelism from runtime.GOMAXPROCS(0) to honor the user's resource request.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{
			NodeAssignStmt,
			NodeValueSpec,
			NodeKeyValueExpr,
			NodeCallExpr,
			NodeForStmt,
			NodeRangeStmt,
		},
		Categories: []Category{CategoryPerformance, CategorySuspicious},
		KnownLimitations: []string{
			"A runtime.NumCPU result is followed only through parentheses, conversions, the +, -, *, /, %, <<, and >> operators, and the min and max builtins; a value stored in a variable first, or returned from a helper, is not followed.",
			"An assignment, variable declaration, or keyed composite-literal field counts as a worker count only when the destination name contains worker, concurren, parallel, goroutine, pool, thread, or procs, ignoring case, so a metric named that way is reported and a worker count named otherwise is not.",
			"Only <, <=, >, and >= loop conditions and range operands count as loop bounds; a != condition is not reported, and a loop that walks per-CPU data is reported like any other loop bound.",
			"Call arguments other than the sizes passed to make and the value passed to runtime.GOMAXPROCS are not followed, so limits such as errgroup.Group.SetLimit and semaphore.NewWeighted are not reported.",
			"No fix is offered because replacing the value changes how much work the program starts.",
		},
		Examples: []Example{
			{
				Title: "Size workers from GOMAXPROCS",
				Incorrect: "config.Workers = runtime.NumCPU()",
				Correct: "config.Workers = runtime.GOMAXPROCS(0)",
			},
		},
	}
}

func (numCPUParallelismRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	if ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf("numcpu-parallelism requires type information")
	}
	info := ctx.Info()
	type sink struct {
		value ast.Expr
		use string
		help string
	}
	var sinks []sink
	switch value := node.(type) {
	case *ast.AssignStmt:
		if len(value.Lhs) != len(value.Rhs) {
			return nil, nil
		}
		for index, target := range value.Lhs {
			if numCPUSizingName(destinationName(target)) {
				sinks = append(
					sinks,
					sink{value: value.Rhs[index], use: "a worker count"},
				)
			}
		}
	case *ast.ValueSpec:
		if len(value.Names) != len(value.Values) {
			return nil, nil
		}
		for index, name := range value.Names {
			if numCPUSizingName(name.Name) {
				sinks = append(
					sinks,
					sink{value: value.Values[index], use: "a worker count"},
				)
			}
		}
	case *ast.KeyValueExpr:
		if numCPUSizingName(destinationName(value.Key)) {
			sinks = append(sinks, sink{value: value.Value, use: "a worker count"})
		}
	case *ast.CallExpr:
		if numCPUBuiltin(info, value, "make") {
			for _, argument := range value.Args[1:] {
				sinks = append(sinks, sink{value: argument, use: "a buffer size"})
			}
		}
		if len(value.Args) == 1 &&
			exactPackageFunction(
				restrictionCallObject(info, value),
				"runtime",
				"GOMAXPROCS",
			) {
			sinks = append(
				sinks,
				sink{
					value: value.Args[0],
					use: "GOMAXPROCS",
					help: "remove the call; the runtime sizes GOMAXPROCS from the CPU limit, and runtime.SetDefaultGOMAXPROCS restores that default",
				},
			)
		}
	case *ast.ForStmt:
		condition, _ := ast.Unparen(value.Cond).(*ast.BinaryExpr)
		if condition != nil && numCPUOrdering(condition.Op) {
			sinks = append(
				sinks,
				sink{value: condition.X, use: "a loop bound"},
				sink{value: condition.Y, use: "a loop bound"},
			)
		}
	case *ast.RangeStmt:
		sinks = append(sinks, sink{value: value.X, use: "a loop bound"})
	default:
		return nil, fmt.Errorf("numcpu-parallelism received unsupported node %T", node)
	}
	findings := make([]Finding, 0)
	for _, candidate := range sinks {
		call := numCPUSource(info, candidate.value)
		if call == nil {
			continue
		}
		range_, err := ctx.Range(call)
		if err != nil {
			return nil, err
		}
		help := candidate.help
		if help == "" {
			help = "use runtime.GOMAXPROCS(0), which follows the CPU limit since Go 1.25"
		}
		findings = append(
			findings,
			Finding{
				MessageKey: "numcpu-parallelism",
				Message: fmt.Sprintf(
					"runtime.NumCPU() sizes %s but ignores the container CPU limit",
					candidate.use,
				),
				Range: range_,
				Help: help,
			},
		)
	}
	return findings, nil
}

// numCPUSource returns the runtime.NumCPU call whose value the expression
// carries through parentheses, conversions, arithmetic, and min or max.
func numCPUSource(info *types.Info, expression ast.Expr) *ast.CallExpr {
	switch value := ast.Unparen(expression).(type) {
	case *ast.CallExpr:
		if len(value.Args) == 0 &&
			exactPackageFunction(
				restrictionCallObject(info, value),
				"runtime",
				"NumCPU",
			) {
			return value
		}
		if len(value.Args) == 1 && info.Types[value.Fun].IsType() {
			return numCPUSource(info, value.Args[0])
		}
		if numCPUBuiltin(info, value, "min") || numCPUBuiltin(info, value, "max") {
			for _, argument := range value.Args {
				if call := numCPUSource(info, argument); call != nil {
					return call
				}
			}
		}
	case *ast.BinaryExpr:
		switch value.Op {
		case token.ADD, token.SUB, token.MUL, token.QUO, token.REM, token.SHL, token.SHR:
			if call := numCPUSource(info, value.X); call != nil {
				return call
			}
			return numCPUSource(info, value.Y)
		}
	}
	return nil
}

func numCPUBuiltin(info *types.Info, call *ast.CallExpr, name string) bool {
	identifier, _ := ast.Unparen(call.Fun).(*ast.Ident)
	if identifier == nil || identifier.Name != name {
		return false
	}
	_, builtin := info.Uses[identifier].(*types.Builtin)
	return builtin && len(call.Args) > 0
}

func numCPUOrdering(operator token.Token) bool {
	switch operator {
	case token.LSS, token.LEQ, token.GTR, token.GEQ:
		return true
	default:
		return false
	}
}

// destinationName returns the identifier, field, or key name an assignment
// target or composite-literal key names, or an empty string.
func destinationName(expression ast.Expr) string {
	switch value := ast.Unparen(expression).(type) {
	case *ast.Ident:
		return value.Name
	case *ast.SelectorExpr:
		return value.Sel.Name
	default:
		return ""
	}
}

func numCPUSizingName(name string) bool {
	lowered := strings.ToLower(name)
	for _, part := range numCPUSizingNameParts {
		if strings.Contains(lowered, part) {
			return true
		}
	}
	return false
}
