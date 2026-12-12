package rules

import (
	"cmp"
	"fmt"
	"go/ast"
	"go/token"
	"hash/fnv"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
)

const duplicateCodeBlockID = "duplicate-code-block"

type duplicateCodeBlockRule struct{}

// NewDuplicateCodeBlockRule constructs the rule for blocks of code a
// package repeats with the same syntax shape.
func NewDuplicateCodeBlockRule() Rule {
	return duplicateCodeBlockRule{}
}

func (duplicateCodeBlockRule) Metadata() Metadata {
	threshold := IntegerOption(150)
	lowest := int64(10)
	highest := int64(100000)
	return Metadata{
		ID: duplicateCodeBlockID,
		Summary: "detects blocks of code a package repeats with the same syntax shape",
		Documentation: "Copied code has to be fixed in every copy, and the copies drift apart. The rule is adapted from golangci-lint's dupl: it compares the shape of syntax trees, the kinds of their nodes in order while ignoring names, literal values and operators, and reports each run of consecutive sibling nodes, such as statements in a block or declarations in a file, whose subtrees together hold at least threshold nodes, 150 by default as in dupl, and whose shape another run in the package's non-test files repeats. Matches are reported largest first, naming another copy; a copy inside an already reported match is not reported again.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		Categories: []Category{CategoryMaintainability},
		Options: []OptionMetadata{
			{
				Name: "threshold",
				Summary: "minimum number of syntax nodes in a reported block",
				Kind: OptionInteger,
				Default: &threshold,
				Minimum: &lowest,
				Maximum: &highest,
			},
		},
		KnownLimitations: []string{
			"Each package is compared on its own, and test files and generated files are not compared.",
			"Copies that differ in a single node kind, such as a call where the other has a conversion, are not matched, while code with the same shape but different meaning is.",
			"Literal values, and entries, rows and signs made only of them, do not count toward the threshold, unlike dupl's token count, so lookup tables are not reported.",
			"A run made of one repeating pattern, such as a list of similar registration calls, or whose copies directly follow each other in one block, is not reported, much as dupl leaves out repetitive matches.",
			"Unlike dupl, which finds repeated runs with a suffix tree over the whole token stream, the rule compares runs of siblings, so the node counts and the extent of a match can differ from dupl's.",
		},
		Examples: []Example{
			{
				Title: "Extract the repeated steps",
				Incorrect: "func a() { /* twenty statements */ }\nfunc b() { /* the same twenty statements */ }",
				Correct: "func steps() { /* twenty statements */ }\nfunc a() { steps() }\nfunc b() { steps() }",
			},
		},
	}
}

// shapeNode is a syntax node reduced to its kind, with the hash and the
// counted node size of its subtree.
type shapeNode struct {
	node ast.Node
	hash uint64
	size int
	children []*shapeNode
}

// shapeList is one list of sibling shapes, with prefix sums of their
// sizes and rolling hashes, so any run's size and key cost O(1).
type shapeList struct {
	file PackageFile
	siblings []*shapeNode
	sizes []int
	prefixes []uint64
	powers []uint64
}

const shapeBase = 1099511628211

func newShapeList(file PackageFile, siblings []*shapeNode) *shapeList {
	list := &shapeList{
		file: file,
		siblings: siblings,
		sizes: make([]int, len(siblings) + 1),
		prefixes: make([]uint64, len(siblings) + 1),
		powers: make([]uint64, len(siblings) + 1),
	}
	list.powers[0] = 1
	for index, sibling := range siblings {
		list.sizes[index + 1] = list.sizes[index] + sibling.size
		list.prefixes[index + 1] = list.prefixes[index] * shapeBase + sibling.hash
		list.powers[index + 1] = list.powers[index] * shapeBase
	}
	return list
}

// shapeRun is a run of consecutive siblings in one list.
type shapeRun struct {
	list *shapeList
	start, end int
}

func (run shapeRun) size() int {
	return run.list.sizes[run.end] - run.list.sizes[run.start]
}

func (run shapeRun) key() uint64 {
	list := run.list
	return list.prefixes[run.end] - list.prefixes[run.start] * list.powers[run.end - run.start]
}

func (run shapeRun) hashes() []*shapeNode {
	return run.list.siblings[run.start:run.end]
}

func (run shapeRun) first() ast.Node {
	return run.list.siblings[run.start].node
}

func (run shapeRun) last() ast.Node {
	return run.list.siblings[run.end - 1].node
}

func sameShape(left, right *shapeNode) bool {
	return left.hash == right.hash
}

func (duplicateCodeBlockRule) RunPackage(ctx *PackageContext) ([]PackageFinding, error) {
	if ctx == nil || ctx.FileSet() == nil {
		return nil, fmt.Errorf("%s requires a package", duplicateCodeBlockID)
	}
	threshold, found := ctx.IntegerOption("threshold")
	if !found {
		return nil, fmt.Errorf("%s requires the threshold option", duplicateCodeBlockID)
	}
	// Each sibling list yields, from every start, the shortest run that
	// reaches the threshold. Runs with the same rolling key are compared
	// in full, so a hash collision only splits a key into groups.
	keyed := make(map[uint64][]int)
	var groups [][]shapeRun
	type groupList struct {
		group int
		list *shapeList
	}
	lastEnd := make(map[groupList]int)
	for _, file := range ctx.Files() {
		if !file.Target() ||
			!ctx.OwnsTarget(file) ||
			file.Source() == nil ||
			strings.HasSuffix(file.Source().Path(), "_test.go") {
			continue
		}
		var visit func(*shapeNode)
		visit = func(parent *shapeNode) {
			// No list below a subtree smaller than the threshold reaches it.
			if int64(parent.size) < threshold {
				return
			}
			list := newShapeList(file, parent.children)
			// Sizes are never negative, so the shortest run's end only
			// moves forward as its start does.
			end := 0
			for start := range list.siblings {
				for end < len(list.siblings) &&
					int64(list.sizes[end] - list.sizes[start]) < threshold {
					end++
				}
				run := shapeRun{list: list, start: start, end: end}
				if int64(run.size()) < threshold || periodic(run) {
					continue
				}
				index := slices.IndexFunc(
					keyed[run.key()],
					func(group int) bool {
						return slices.EqualFunc(
							groups[group][0].hashes(),
							run.hashes(),
							sameShape,
						)
					},
				)
				if index < 0 {
					keyed[run.key()] = append(keyed[run.key()], len(groups))
					groups = append(groups, nil)
					index = len(keyed[run.key()]) - 1
				}
				group := keyed[run.key()][index]
				// Runs of one list arrive by start, so a run that overlaps
				// the group's last kept run in the list is dropped.
				if kept, found := lastEnd[groupList{group, list}];
					found && start < kept {
					continue
				}
				groups[group] = append(groups[group], run)
				lastEnd[groupList{group, list}] = end
			}
			for _, child := range parent.children {
				visit(child)
			}
		}
		visit(syntaxShape(file.Syntax()))
	}
	var matches [][]shapeRun
	for _, runs := range groups {
		if len(runs) >= 2 {
			matches = append(matches, extendRuns(runs))
		}
	}
	slices.SortStableFunc(
		matches,
		func(left, right []shapeRun) int {
			return cmp.Compare(right[0].size(), left[0].size())
		},
	)
	covered := make(map[string][]shapeRun)
	inside := func(run shapeRun) bool {
		return slices.ContainsFunc(
			covered[run.list.file.Source().Path()],
			func(outer shapeRun) bool {
				return outer.first().Pos() <= run.first().Pos() &&
					run.last().End() <= outer.last().End()
			},
		)
	}
	var findings []PackageFinding
	for _, runs := range matches {
		if adjacentInOneList(runs) {
			continue
		}
		var fresh []int
		for index, run := range runs {
			if !inside(run) {
				fresh = append(fresh, index)
			}
		}
		for _, run := range runs {
			path := run.list.file.Source().Path()
			covered[path] = append(covered[path], run)
		}
		for _, index := range fresh {
			run, other := runs[index], runs[(index + 1) % len(runs)]
			range_, err := run.list.file.PositionRange(
				run.first().Pos(),
				run.last().End(),
			)
			if err != nil {
				return nil, err
			}
			otherStart := ctx.FileSet().PositionFor(other.first().Pos(), false)
			otherEnd := ctx.FileSet().PositionFor(other.last().End(), false)
			findings = append(
				findings,
				PackageFinding{
					File: run.list.file,
					Finding: Finding{
						MessageKey: duplicateCodeBlockID,
						Message: fmt.Sprintf(
							"this block repeats the shape of %s:%d-%d (%d syntax nodes)",
							filepath.Base(
								other.list.file.Source().Path(),
							),
							otherStart.Line,
							otherEnd.Line,
							run.size(),
						),
						Range: range_,
						Help: "extract the shared code into a function, or keep the copies only if they will change independently",
					},
				},
			)
		}
	}
	return findings, nil
}

// periodic reports whether a run repeats one pattern, as a list of
// similar statements does, also after one leading sibling such as a map
// literal's type or a setup line.
func periodic(run shapeRun) bool {
	siblings := run.hashes()
	for _, rest := range [][]*shapeNode{siblings, siblings[1:]} {
		for period := 1; period <= len(rest) / 2; period++ {
			repeats := true
			for index := period; index < len(rest) && repeats; index++ {
				repeats = rest[index].hash == rest[index - period].hash
			}
			if repeats {
				return true
			}
		}
	}
	return false
}

// extendRuns grows every run to the right while all runs' next siblings
// have the same shape and no run grows into another.
func extendRuns(runs []shapeRun) []shapeRun {
	runs = slices.Clone(runs)
	for {
		if runs[0].end >= len(runs[0].list.siblings) {
			return runs
		}
		next := runs[0].list.siblings[runs[0].end].hash
		for _, run := range runs {
			if run.end >= len(run.list.siblings) ||
				run.list.siblings[run.end].hash != next {
				return runs
			}
			for _, other := range runs {
				if run.list == other.list && other.start == run.end {
					return runs
				}
			}
		}
		for index := range runs {
			runs[index].end++
		}
	}
}

// adjacentInOneList reports whether the runs follow each other directly in
// one sibling list, a repetitive pattern rather than a copy.
func adjacentInOneList(runs []shapeRun) bool {
	for _, run := range runs[1:] {
		if run.list != runs[0].list {
			return false
		}
	}
	ordered := slices.Clone(runs)
	slices.SortFunc(
		ordered,
		func(left, right shapeRun) int {
			return cmp.Compare(left.start, right.start)
		},
	)
	for index := 1; index < len(ordered); index++ {
		if ordered[index].start != ordered[index - 1].end {
			return false
		}
	}
	return true
}

// syntaxShape reduces a syntax tree to node kinds, leaving out comments,
// the package clause and imports. A literal, and an entry, row or sign
// made only of literals, is data and has size 0.
func syntaxShape(root ast.Node) *shapeNode {
	var stack []*shapeNode
	var result *shapeNode
	ast.Inspect(
		root,
		func(node ast.Node) bool {
			if node == nil {
				done := stack[len(stack) - 1]
				stack = stack[:len(stack) - 1]
				digest := fnv.New64a()
				digest.Write([]byte(reflect.TypeOf(done.node).Elem().Name()))
				size := 0
				for _, child := range done.children {
					fmt.Fprintf(digest, "(%x)", child.hash)
					size += child.size
				}
				done.hash = digest.Sum64()
				switch done.node.(type) {
				case *ast.BasicLit:
				case *ast.KeyValueExpr, *ast.UnaryExpr, *ast.CompositeLit:
					if size > 0 {
						done.size = size + 1
					}
				default:
					done.size = size + 1
				}
				if len(stack) == 0 {
					result = done
				} else {
					parent := stack[len(stack) - 1]
					parent.children = append(parent.children, done)
				}
				return true
			}
			switch value := node.(type) {
			case *ast.Comment, *ast.CommentGroup:
				return false
			case *ast.Ident:
				// The package clause is no code to copy.
				if file, ok := root.(*ast.File); ok && value == file.Name {
					return false
				}
			case *ast.GenDecl:
				if value.Tok == token.IMPORT {
					return false
				}
			}
			stack = append(stack, &shapeNode{node: node})
			return true
		},
	)
	return result
}
