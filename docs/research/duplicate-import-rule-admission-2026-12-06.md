# Duplicate Import Rule Admission, 2026-12-06

## Convention

Go accepts one import path more than once in a file as long as each import
has its own name:

```go
import (
	"fmt"
	format "fmt"
)
```

This is rarely intended. It usually comes from a refactor or a tool that
added a second import, and a reader has to work out that two names mean one
package. Staticcheck reports it as ST1019 and enables it by default. This is
part of finishing Staticcheck parity for DEVELOP-6525; the earlier parity
table left ST1019 out of scope as a style choice, which the preset policy
does not allow.

## Existing Coverage

`blank-import-in-library` reports blank imports in library packages. No
Glippy rule reports a package imported twice.

## Contract

The syntax rule groups each file's imports by import path, after
unquoting, and reports the first import of every path imported under more
than one name: "package "fmt" is being imported more than once". Blank
imports are ignored, so a package imported both for its side effects and
for its API is allowed, and `unsafe` is never reported because cgo-generated
code imports it a second time. Both follow Staticcheck.

## Near Misses

The catalog fixture is Staticcheck's CheckDuplicatedImports fixture: three
imports of fmt and two of os report once each; net/http, a blank pprof next
to a named one, and a blank strconv next to the first named strconv do not;
unsafe imported three times does not. A raw-string import path is added and
is reported with its plain duplicate.

## Parity With Staticcheck

Covered. On the fixture the rule reports the same three imports as
Staticcheck. Glippy compares unquoted paths, so `"strings"` and a raw
`strings` path count as one package where Staticcheck compares the quoted
text; nobody writes raw import paths, so this only widens the rule.

## Preset

`restriction`. A second name is sometimes deliberate, for example during a
staged rename, and Staticcheck's own documentation tells such code bases to
turn the check off.

## Tier, Generated Files, Versions, And Suppressions

Syntax tier on files. It skips generated files, supports Go 1.25 and later,
and honours ordinary suppressions and `//lint:ignore ST1019`.

## Fix

None. Removing one import means renaming every use of its name.

## Frequency, Cost, And Dogfood

A read-only run over the 10 mono applications (mono at ae64a43e27) and the
93 golib `go-*` modules found no reports, so the rule is preventive. Each
file costs one pass over its imports.

## Compatibility

A new rule in the opt-in `restriction` preset. It adds findings only for
projects that enable it and ships in a minor release.
