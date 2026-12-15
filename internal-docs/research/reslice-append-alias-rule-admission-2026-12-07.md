# Reslice Append Alias Rule Admission, 2026-12-07

## Candidate

The [strict rules survey](strict-rules-survey-2026-12-03.md) listed
"append through a reslice into another variable", `b := append(a[:i], x)`,
from the borrow checker's aliasing rules and gocritic's `appendAssign`. It
found one syntactic hit, over an array, and dropped the candidate as having
no real hits. DEVELOP-6714 (audit row B4) asks for it again, because zero
hits is not a reason to reject a rule. This record admits
`reslice-append-alias` to the suspicious preset.

## Existing Coverage

- `append-result-to-other-slice` (restriction, gocritic `appendAssign`)
  reports a plain assignment `x = append(y, ...)` whose base differs from
  the target, including a reslice of a slice. It skips declarations such as
  `b := append(a[:i], x)` and bases that slice an array, and it does not
  look at whether the base is used again, so it also reports a deliberate
  new slice built from a prefix that is then discarded.
- `shared-append-base` (suspicious) reports two appends to the same base
  variable whose results go to different variables. It follows a base
  named directly, not a slice expression of it.
- `ignored-append-result` reports a result assigned to the blank
  identifier; this rule leaves that shape to it.

No rule reported a reslice append whose base is still read.

## Contract

`a[:i]` shares `a`'s backing array, and has room up to `a`'s capacity, so
`append(a[:i], v)` stores `v` in `a[i]`. Removing an element with
`b := append(a[:i], a[i+1:]...)` shifts `a`'s own elements left. The
defect is that `a` is used again and sees values it never stored.

The rule reports a declaration (`:=` or `var`) or plain assignment whose
value is `append` with at least one appended value, when:

- the base is a two-index slice expression of a local variable or
  parameter, of slice or array type, named directly;
- its high bound is present and is not `len` of that variable, because a
  slice up to the length appends past the variable's visible elements;
- the target is a different variable and not the blank identifier;
- the base variable is used on a path that follows the statement. The
  search reads the statements after it in its block; when the block falls
  through, it continues after the enclosing `if`, `switch`, `select`, plain
  block or loop, up to the end of the function or function literal. It
  stops at a `return`, `break`, `continue` or `goto`, at a call that
  ends the goroutine or the process (`panic`, `os.Exit`, `runtime.Goexit`,
  and the `Fatal`, `Panic`, `FailNow` and `Skip` families of `log` and
  `testing`), at the end of a loop without a condition, and at an assignment that replaces
  the variable, after counting a read on that assignment's right side.
  Inside a compound statement, a replacement written before the first use
  also ends the search. `len` and `cap` of the variable are not uses,
  because neither sees the shared elements; an element assignment such as
  `a[j] = v` is a use, because it writes the shared array. A use reached
  only on a later iteration of a loop around the append is not followed:
  it may read only indexes below the slice bound, which the append does
  not change.

A full slice expression `a[lo:hi:max]` is not reported: limiting the
capacity is the idiom for forcing a copy.

Arrays are included. `arr[:i]` has the array's capacity, so the append
writes into the array exactly as it does for a slice. The survey's one
array hit used a scratch array as a buffer and never read the array again,
which this rule does not report.

The finding is on the append call, with the later use as a related
location labelled "still used here".

Positives with fixtures: a `:=` declaration, a `var` declaration with a
low bound, a plain assignment that removes an element, an array base, a
use in a later function literal, an element write after the append, and
uses after the range loop, the labeled counted loop, the `if`-`else if`
chain, the `switch` case, the `select` case and the plain block that hold
the append. Near misses with fixtures: only `len` and `cap` of the
base after the append, a use earlier in the enclosing loop, a branch that
returns after the append while the base is returned on the other path, a
base used only after a `log.Fatal` branch that holds the append, a
base replaced by an assignment or a `:=` redeclaration before its next
read, a replacement inside an `if` before a read there, code after a loop
without a condition, an append in an `if` statement's init, the same
variable as target, a missing high bound, `len` of the base as the high
bound, a full slice expression, no appended values, no later use, a later
replacing assignment, a shadowing variable, the blank identifier, a use
only before the append, a call result as the base, a package variable as
the base, a function without a body, and a package-level function literal.

## Frequency And Classification

A capped, read-only run over 92 golib modules and the eight application
modules of the external application codebase that the run covers reports
no findings. One golib module did not load because of a type error in its
own tests. A syntactic search of the same trees for a reslice appended
into another variable finds four sites, and none qualifies: two use a full
slice expression, and two slice an array to its full length, whose append
copies. The run used an earlier form of the rule that counted every use
positioned after the append, including `len` and `cap` and uses on other
paths. The current search only removes findings from that form, so the
result stands.

`append-result-to-other-slice` ran in the same pass and reported two plain
assignments, both appends to a plain variable rather than a reslice, so
the two rules do not overlap on this corpus.

## Presets

Every shape the rule reports writes into an array that code on a
following path still reads or writes, so it is wrong whenever the bound
is below len(a) at run time, which always overwrites a's visible
elements, and the later use reads an index at or above the bound. The
rule proves neither, so it is soundly preventive, not proof of a defect.
The run found no correct code that matches. The rule goes to the
suspicious preset rather than restriction, which the audit row expected,
because its hits are not legitimate uses of the pattern. A base known to
have no spare capacity is the one false-positive boundary, listed in the
rule's limitations.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types to resolve the base variable and the builtin `append`
and `len`. It visits function declarations, skips generated files and
packages with type errors, supports Go 1.25 and later, and honors ordinary
suppressions.

## Fix

None. Whether the result should share the base's elements is a program
decision; the help suggests `slices.Clone` or a full slice expression.

## Compatibility

The rule is new and opt-in. It changes no profile, so this is a minor
change.
