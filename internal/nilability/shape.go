package nilability

import (
	"slices"
)

// maxFieldDepth bounds a field path, and maxShapePaths the paths of one
// struct type that a shape tracks.
const (
	maxFieldDepth = 3
	maxShapePaths = 16
)

// FieldPath is a sequence of struct field indexes from a pointer to a
// struct or a struct value, each step loading a pointer-to-struct field
// and the last one any nil-capable field, as in `r.next.inner.p`.
type FieldPath struct {
	Fields [maxFieldDepth]uint16
	Len uint8
}

func comparePaths(left, right FieldPath) int {
	for index := range min(left.Len, right.Len) {
		if left.Fields[index] != right.Fields[index] {
			return int(left.Fields[index]) - int(right.Fields[index])
		}
	}
	return int(left.Len) - int(right.Len)
}

// ShapeEntry is the state of one field path of a result.
type ShapeEntry struct {
	Path FieldPath
	Result Result
}

// Shape holds, sorted by path, the field paths of a pointer-to-struct or
// struct result that may be nil after the call: a path it leaves out is
// Unknown. The paths come from the result's type alone (shapePaths), so a shape
// stays bounded and only rises as solving goes on.
type Shape []ShapeEntry

func (s Shape) entry(path FieldPath) (Result, bool) {
	index, found := slices.BinarySearchFunc(
		s,
		path,
		func(entry ShapeEntry, path FieldPath) int {
			return comparePaths(entry.Path, path)
		},
	)
	if !found {
		return Result{}, false
	}
	return s[index].Result, true
}

// joinShapes joins two shapes path by path; a path missing from one side
// is at most Unknown there, so the other side's entry stands. The result
// never shares an operand's backing array, so picking its reasons later
// cannot write into a callee's summary.
func joinShapes(left, right Shape, join func(left, right Result) Result) Shape {
	if len(left) == 0 {
		return slices.Clone(right)
	}
	if len(right) == 0 {
		return slices.Clone(left)
	}
	joined := make(Shape, 0, max(len(left), len(right)))
	for len(left) > 0 || len(right) > 0 {
		switch {
		case len(right) == 0 ||
			len(left) > 0 && comparePaths(left[0].Path, right[0].Path) < 0:
			joined = append(joined, left[0])
			left = left[1:]
		case len(left) == 0 || comparePaths(left[0].Path, right[0].Path) > 0:
			joined = append(joined, right[0])
			right = right[1:]
		default:
			joined = append(
				joined,
				ShapeEntry{
					Path: left[0].Path,
					Result: join(left[0].Result, right[0].Result),
				},
			)
			left, right = left[1:], right[1:]
		}
	}
	return joined
}

// joinAllShapes joins the shapes of each result.
func joinAllShapes(left, right []Shape, join func(left, right Result) Result) []Shape {
	if len(left) == 0 && len(right) == 0 {
		return nil
	}
	if len(left) == 0 {
		left = make([]Shape, len(right))
	}
	if len(right) == 0 {
		right = make([]Shape, len(left))
	}
	joined := make([]Shape, len(left))
	for index := range joined {
		joined[index] = joinShapes(left[index], right[index], join)
	}
	return joined
}

func shapesEqual(left, right []Shape) bool {
	if len(left) == 0 || len(right) == 0 {
		return len(shapeEntries(left)) == 0 && len(shapeEntries(right)) == 0
	}
	return slices.EqualFunc(
		left,
		right,
		func(left, right Shape) bool {
			return slices.Equal(left, right)
		},
	)
}

func shapeEntries(shapes []Shape) Shape {
	var all Shape
	for _, shape := range shapes {
		all = append(all, shape...)
	}
	return all
}
