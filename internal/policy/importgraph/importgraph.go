// Package importgraph gives policy analyzers the complete import graph of
// the packages a build loads, including imports that export data omits
// because only function bodies use them.
package importgraph

import (
	"fmt"
	"go/types"
	"reflect"
	"slices"
	"sync"

	"golang.org/x/tools/go/analysis"
)

// Graph maps each package path in a build to the package paths it imports.
// It is loaded on first use, so analyzers that never ask for it cost
// nothing.
type Graph struct {
	once sync.Once
	load func() (map[string][]string, error)
	imports map[string][]string
	err error
	mu sync.Mutex
	chains map[chainKey][]string
}

type chainKey struct {
	start string
	target string
}

// NewGraph returns a graph of imports.
func NewGraph(imports map[string][]string) *Graph {
	return Load(
		func() (map[string][]string, error) {
			return imports, nil
		},
	)
}

// Load returns a graph that calls load once, on first use. A load error is
// returned by every query.
func Load(load func() (map[string][]string, error)) *Graph {
	return &Graph{load: load}
}

func (g *Graph) loaded() (map[string][]string, error) {
	g.once.Do(
		func() {
			imports, err := g.load()
			if err != nil {
				g.err = err
				return
			}
			g.imports = make(map[string][]string, len(imports))
			for path, imported := range imports {
				sorted := slices.Clone(imported)
				slices.Sort(sorted)
				g.imports[path] = slices.Compact(sorted)
			}
		},
	)
	return g.imports, g.err
}

// Chain returns the shortest import chain from start to a package for which
// match reports true, starting with start itself, or nil when none is
// reachable. Ties go to the chain that is first in import-path order. target
// names what match selects; chains are remembered per start and target, so
// match must give the same answers for the same target. A start that the
// graph does not hold is an error, because its chains would silently be
// missing.
func (g *Graph) Chain(start, target string, match func(string) bool) ([]string, error) {
	imports, err := g.loaded()
	if err != nil {
		return nil, err
	}
	if _, found := imports[start]; !found {
		return nil, fmt.Errorf("package %s is not in the import graph", start)
	}
	key := chainKey{start: start, target: target}
	g.mu.Lock()
	defer g.mu.Unlock()
	if chain, found := g.chains[key]; found {
		return slices.Clone(chain), nil
	}
	if g.chains == nil {
		g.chains = make(map[chainKey][]string)
	}
	chain := shortestChain(imports, start, match)
	g.chains[key] = chain
	return slices.Clone(chain), nil
}

func shortestChain(imports map[string][]string, start string, match func(string) bool) []string {
	previous := map[string]string{start: ""}
	queue := []string{start}
	for len(queue) != 0 {
		current := queue[0]
		queue = queue[1:]
		if match(current) {
			chain := []string{current}
			for current != start {
				current = previous[current]
				chain = append(chain, current)
			}
			slices.Reverse(chain)
			return chain
		}
		for _, imported := range imports[current] {
			if _, seen := previous[imported]; !seen {
				previous[imported] = current
				queue = append(queue, imported)
			}
		}
	}
	return nil
}

// ResultType is the result type of every analyzer New returns. Glippy's
// policy adapter recognizes a prerequisite by this type and supplies a graph
// from a metadata load of the same packages instead of running it, because
// Glippy type-checks dependencies from export data, which omits imports
// that only function bodies use.
var ResultType = reflect.TypeFor[*Graph]()

// New returns a fresh prerequisite analyzer whose result is the import graph
// of the analyzed package and its dependencies. Its own Run walks the
// type-checked imports, which is complete only when dependencies were
// type-checked from source, as analysistest does.
func New() *analysis.Analyzer {
	return &analysis.Analyzer{
		Name: "importgraph",
		Doc: "importgraph provides the complete package import graph to policy analyzers.",
		ResultType: ResultType,
		Run: func(pass *analysis.Pass) (any, error) {
			imports := make(map[string][]string)
			var visit func(*types.Package)
			visit = func(package_ *types.Package) {
				if _, seen := imports[package_.Path()]; seen {
					return
				}
				imported := package_.Imports()
				paths := make([]string, len(imported))
				for index, dependency := range imported {
					paths[index] = dependency.Path()
				}
				imports[package_.Path()] = paths
				for _, dependency := range imported {
					visit(dependency)
				}
			}
			visit(pass.Pkg)
			return NewGraph(imports), nil
		},
	}
}
