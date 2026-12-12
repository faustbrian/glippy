package rules

import (
	"cmp"
	"fmt"
	"go/ast"
	"go/token"
	"hash/fnv"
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
		Documentation: "Copied code has to be fixed in every copy, and the copies drift apart. The rule is adapted from golangci-lint's dupl: it compares the shape of syntax trees, the kinds of their nodes in order while ignoring names, literal values and operators, and reports each run of consecutive sibling nodes, such as statements in a block or declarations in a file, whose subtrees together hold at least threshold nodes, 150 by default as in dupl, and whose shape another run in the package's non-test files repeats. Each copy is reported once, at its largest match, naming the other copy.",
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
			"Literal values do not count toward the threshold, unlike dupl's token count, so lookup tables of literals are not reported.",
			"A run whose copies directly follow each other in the same block, such as a table of similar statements, is not reported, much as dupl leaves out repetitive matches.",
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

// shapeNode is a syntax node reduced to its kind, with the hash and node
// count of its subtree.
type shapeNode struct {
	node ast.Node
	hash uint64
	size int
	children []*shapeNode
}

// shapeRun is a run of consecutive siblings in one file.
type shapeRun struct {
	file PackageFile
	siblings []*shapeNode
	start, end int
}

func (run shapeRun) size() int {
	total := 0
	for _, sibling := range run.siblings[run.start:run.end] {
		total += sibling.size
	}
	return total
}

func (run shapeRun) key() uint64 {
	digest := fnv.New64a()
	for _, sibling := range run.siblings[run.start:run.end] {
		fmt.Fprintf(digest, "%x,", sibling.hash)
	}
	return digest.Sum64()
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
	// reaches the threshold.
	groups := make(map[uint64][]shapeRun)
	var keys []uint64
	for _, file := range ctx.Files() {
		if !file.Target() ||
			!ctx.OwnsTarget(file) ||
			file.Source() == nil ||
			strings.HasSuffix(file.Source().Path(), "_test.go") {
			continue
		}
		var visit func(*shapeNode)
		visit = func(parent *shapeNode) {
			// Sizes are never negative, so the shortest run's end only
			// moves forward as its start does.
			end, total := 0, 0
			for start, sibling := range parent.children {
				for end < len(parent.children) && int64(total) < threshold {
					total += parent.children[end].size
					end++
				}
				if int64(total) >= threshold {
					run := shapeRun{
						file: file,
						siblings: parent.children,
						start: start,
						end: end,
					}
					key := run.key()
					if _, seen := groups[key]; !seen {
						keys = append(keys, key)
					}
					groups[key] = append(groups[key], run)
				}
				total -= sibling.size
			}
			for _, child := range parent.children {
				visit(child)
			}
		}
		visit(syntaxShape(file.Syntax()))
	}
	var matches [][]shapeRun
	for _, key := range keys {
		runs := separateRuns(groups[key])
		if len(runs) < 2 {
			continue
		}
		matches = append(matches, extendRuns(runs))
	}
	slices.SortStableFunc(
		matches,
		func(left, right []shapeRun) int {
			return cmp.Compare(right[0].size(), left[0].size())
		},
	)
	var covered []shapeRun
	contains := func(outer, inner shapeRun) bool {
		return outer.file.Source().Path() == inner.file.Source().Path() &&
			outer.siblings[outer.start].node.Pos() <=
				inner.siblings[inner.start].node.Pos() &&
			inner.siblings[inner.end - 1].node.End() <=
				outer.siblings[outer.end - 1].node.End()
	}
	var findings []PackageFinding
	for _, runs := range matches {
		if adjacentInOneList(runs) {
			continue
		}
		var fresh []int
		for index, run := range runs {
			if !slices.ContainsFunc(
				covered,
				func(outer shapeRun) bool {
					return contains(outer, run)
				},
			) {
				fresh = append(fresh, index)
			}
		}
		covered = append(covered, runs...)
		for _, index := range fresh {
			run, other := runs[index], runs[(index + 1) % len(runs)]
			first, last := run.siblings[run.start].node, run.siblings[run.end - 1].node
			range_, err := run.file.PositionRange(first.Pos(), last.End())
			if err != nil {
				return nil, err
			}
			otherStart := ctx.FileSet().Position(other.siblings[other.start].node.Pos())
			otherEnd := ctx.FileSet().Position(other.siblings[other.end - 1].node.End())
			findings = append(
				findings,
				PackageFinding{
					File: run.file,
					Finding: Finding{
						MessageKey: duplicateCodeBlockID,
						Message: fmt.Sprintf(
							"this block repeats the shape of %s:%d-%d (%d syntax nodes)",
							baseName(otherStart.Filename),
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

// separateRuns keeps the runs that do not overlap an earlier kept run in
// the same sibling list.
func separateRuns(runs []shapeRun) []shapeRun {
	var kept []shapeRun
	for _, run := range runs {
		overlaps := slices.ContainsFunc(
			kept,
			func(other shapeRun) bool {
				return sameList(run, other) &&
					run.start < other.end &&
					other.start < run.end
			},
		)
		if !overlaps {
			kept = append(kept, run)
		}
	}
	return kept
}

// extendRuns grows every run to the right while all runs' next siblings
// have the same shape and no run grows into another.
func extendRuns(runs []shapeRun) []shapeRun {
	runs = slices.Clone(runs)
	for {
		for _, run := range runs {
			if run.end >= len(run.siblings) ||
				run.siblings[run.end].hash != runs[0].siblings[runs[0].end].hash {
				return runs
			}
		}
		for _, run := range runs {
			for _, other := range runs {
				if sameList(run, other) && other.start == run.end {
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
	for index := 1; index < len(runs); index++ {
		if !sameList(runs[0], runs[index]) {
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

func sameList(left, right shapeRun) bool {
	return left.file.Source().Path() == right.file.Source().Path() &&
		len(left.siblings) > 0 &&
		len(right.siblings) > 0 &&
		left.siblings[0] == right.siblings[0]
}

func baseName(path string) string {
	return path[strings.LastIndexAny(path, `/\`) + 1:]
}

// syntaxShape reduces a syntax tree to node kinds, leaving out comments,
// the package clause and imports.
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
				// A literal value is data, so a lookup table of literals does
			// not count toward the threshold.
			done.size = 1
			if _, literal := done.node.(*ast.BasicLit); literal {
				done.size = 0
			}
				for _, child := range done.children {
					fmt.Fprintf(digest, "(%x)", child.hash)
					done.size += child.size
				}
				done.hash = digest.Sum64()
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
