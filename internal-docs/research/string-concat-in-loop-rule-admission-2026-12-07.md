# String Concat In Loop Rule Admission, 2026-12-07

## Candidate

DEVELOP-6748 asked for the perfsprint v0.10.1 checks that a golangci-lint
configuration runs and Glippy lacks. This record covers perfsprint's
concat-loop check and admits `string-concat-in-loop` as a performance
rule.

## Existing Coverage

No rule reported strings built by repeated concatenation.

## Contract

The rule reports a variable of the predeclared type `string`, local or
package-level and declared outside a `for` or `range` loop, that the loop
extends with `s += part` or `s = s + part`, where `s` is the leftmost
operand of the sum. Statements in nested blocks, `if` and `else` branches,
`switch`, type switch and `select` clauses, and labeled statements count;
statements in a nested loop belong to that loop. The rule reports once
per variable and loop, at the first concatenation, with the loop keyword
as a related location.

Like perfsprint without its `loop-other-ops` option, the rule leaves a
variable alone when the loop reads it anywhere else, including in the
loop header, a nested loop, or a function literal: a builder would
change what that read sees. Unlike perfsprint, the rule identifies the
variable by its object rather than its name, so a shadowing declaration
does not hide or invent a read, and it also matches `s = s + a + b`.

Each concatenation allocates a new string and copies everything built so
far, so n parts copy O(n²) bytes; a `strings.Builder` grows its buffer
geometrically and copies each part once.

Positives with fixtures: `+=` in a range loop, `s = s + part + ","` and
`+=` in the branches of an `if` in a counted loop, a concatenation inside
a block in a `switch` clause, one in a nested loop reported for that
loop, a package variable, and concatenations in a type switch clause, a
`select` clause and a labeled statement. Near misses with fixtures: a
loop that also reads the variable, a variable declared in the loop,
`s = part + s`, plain assignment, a struct field, a defined string type,
an assignment to two variables, an integer sum, a concatenation inside a
function literal, and one outside any loop. Fixtures pin the fix for a
function-local variable, including a loop with an unlabeled `break`, and
its absence for a package variable, a variable read by a closure called in
the loop, one whose address is taken, a named result, three and two
variables in one loop, and each withholding condition below.

## Frequency And Classification

A capped, read-only run over 92 golib modules and the eight application
modules of the external application codebase that the run covers reports
15 findings, 4 of them in the applications and 4 in test files. Every
finding was inspected and every one is correct: a string built part by
part in a loop that does not otherwise read it. Most loops are short,
such as the digit patterns of a barcode or the segments of a URL path,
so the cost per call is small, but the builder reads as clearly.

## Presets

The ticket places the rule in performance. The findings are correct and
few, so the rule stays there, which the strict and pedantic profiles
enable. The rule does not estimate iteration counts, so a short loop is
reported as well; a suppression with that reason fits where the loop is
known to be short.

## Tier, Generated Files, Versions, And Suppressions

The rule visits `for` and `range` statements with type information. It
skips generated files and packages with type errors, supports Go 1.25 and
later, and honors ordinary suppressions.

## Fix

`use-strings-builder` declares `var sBuilder strings.Builder` before the
loop, replaces each concatenation with `sBuilder.WriteString(part)`, and
appends `s += sBuilder.String()` after the loop, as a suggestion. It adds
the `strings` import. Because the variable holds only part of its value
while the loop runs, the fix is offered only when nothing can read it
then: the variable is declared in the function that holds the loop, is not
a named result, which a deferred function could read after a panic, is
never captured by a function literal there, and never has its address
taken there. A package variable gets no fix. It is withheld for a labeled
loop, for a loop that contains a `return` or a labeled `break` or
`continue` outside function literals, since those can leave the loop
without running the appended statement, and for a function with a `goto`,
which could jump over the inserted declaration. It is withheld when the
loop grows more than one reported variable, because their fixes would
insert at the same place, when the builder name is declared in the
enclosing block, visible before the loop, or used in it, when `strings`
names another package, and when the loop does not start its own line. A
comment in the replaced text withholds it with a `comments` record.

## Compatibility

The rule is new in the performance preset, which the strict and pedantic
profiles enable, so those profiles report more. This is a minor change.
