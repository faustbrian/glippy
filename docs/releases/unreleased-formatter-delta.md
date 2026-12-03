# Unreleased Formatter Delta

This is the formatter-behavior delta since Glippy v1.0.0 for the next
release. Rename it to `<tag>-formatter-delta.md` when that release is
tagged. Every change below makes Glippy output a gofmt fixed point for
the affected construct; the
[Go 1.27.4 corpus audit](../research/go-frontend-audit.md#gofmt-corpus-audit)
found each one. Every change is a correction toward gofmt; none adds a
new layout choice.

Run `glippy fmt --check` or `glippy fmt --diff` to preview the effect on
formatted code before upgrading, then `glippy fmt --write` to adopt it.

| Affected construct | Classification |
| --- | --- |
| Comments before a label | Correction |
| Comments between and after clauses | Correction |
| Empty control-statement blocks | Correction |
| Empty function bodies after a broken header | Correction |
| Trailing comments | Correction |
| Right-hand side after an unbreakable target | Correction |
| Block comments in case lists | Correction |

The executable coverage is `TestFormatGofmtFixedPointRegressions`,
the updated goldens it accompanies in
[`internal/format/format_test.go`](../../internal/format/format_test.go),
and the renderer tests in
[`internal/format/doc/render_test.go`](../../internal/format/doc/render_test.go).

## Comments before a label

A comment group before a label moved to the label column, which is
column zero in a function body. It now stays at body indentation, as
gofmt prints it.

Before:

```go
package sample

func retry() int {
// Leading comment before a label.
again:
	value := next()
	if value == 0 {
		goto again
	}
	return value
}
```

After:

```go
package sample

func retry() int {
	// Leading comment before a label.
again:
	value := next()
	if value == 0 {
		goto again
	}
	return value
}
```

## Comments between and after clauses

A multiline block comment before a case that was indented deeper than
the case keyword moved its opener to the keyword column while its byte-
preserved continuation lines kept their indentation. Comments after the
last case or communication clause moved to the keyword column. Both now
stay at body indentation, as gofmt prints them. Other comments before a
clause still move to the keyword column.

Before:

```go
package sample

func classify(value int) {
	switch value {
	case 1:
		work()
	/*
		 * Explains the next case.
		 */
	case 2:
		work()
	// Notes after the last case.
	}
}
```

After:

```go
package sample

func classify(value int) {
	switch value {
	case 1:
		work()
		/*
		 * Explains the next case.
		 */
	case 2:
		work()
		// Notes after the last case.
	}
}
```

## Empty control-statement blocks

An empty `if`, `else`, `for`, `switch`, type switch, or plain block
rendered as `{}`. It now closes on the next line, as gofmt prints it.
`select {}` keeps one line.

Before:

```go
package sample

func wait(done bool) {
	for !done {}
	if done {} else {}
}
```

After:

```go
package sample

func wait(done bool) {
	for !done {
	}
	if done {
	} else {
	}
}
```

## Empty function bodies after a broken header

An empty function or function-literal body after a header that breaks
rendered as `) {}`. It now closes on the next line, as gofmt prints it.
A header that fits on one line keeps `{}`, and list width boundaries are
unchanged.

Before:

```go
package sample

func broken(
	firstParameterWithALongName int,
	secondParameterWithALongName string,
	third bool,
	fourth bool,
) {}
```

After:

```go
package sample

func broken(
	firstParameterWithALongName int,
	secondParameterWithALongName string,
	third bool,
	fourth bool,
) {
}
```

## Trailing comments

A trailing comment counted as filling the line, so the last breakable
construct of its statement broke even when the code fit. The comment no
longer counts toward the width of the code before it; the comment itself
may exceed the width.

Before:

```go
package sample

func run(first, second int) int {
	value := combine(
		first,
		second,
	) // keep flat
	return value +
		first // sum
}
```

After:

```go
package sample

func run(first, second int) int {
	value := combine(first, second) // keep flat
	return value + first // sum
}
```

## Right-hand side after an unbreakable target

When an assignment target exceeded the width but had no break
opportunity, the right-hand side received an extra continuation level
and its closing delimiter was indented past the statement. The extra
level now applies only when the target can break.

Before:

```go
package sample

func update(root map[string]any) {
	root["Latest_Package_Status"].(map[string]any)["Delivery_Progress_With_A_Much_Longer_Key_Than_Fits"] = json.Number(
			"1.5",
		)
}
```

After:

```go
package sample

func update(root map[string]any) {
	root["Latest_Package_Status"].(map[string]any)["Delivery_Progress_With_A_Much_Longer_Key_Than_Fits"] = json.Number(
		"1.5",
	)
}
```

## Block comments in case lists

A block comment that ended a case-list line after a comma, or began the
line of the next expression, was joined into a flat list where it led
the other expression. The list now keeps those source line breaks.

Before:

```go
package sample

func target(os int) {
	switch os {
	case linux, /* elf */ freebsd:
		work()
	}
}
```

After:

```go
package sample

func target(os int) {
	switch os {
	case linux, /* elf */
		freebsd:
		work()
	}
}
```
