# Staticcheck ST1023 And SA3000 Coverage, 2026-12-05

Two checks from DEVELOP-6525 need no new rule. This record maps them for
the [Staticcheck catch-up queue](../../docs/rule-roadmap.md#staticcheck-catch-up-queue).

## ST1023: Redundant Type In Variable Declaration

`redundant-type-declaration`, in the `pedantic` preset with a safe fix,
already reports a variable declaration whose explicit type is identical to
the type Go infers from its initializer, such as `var b int = 1`. It now
cites ST1023 in its documentation.

On Staticcheck's ST1023 fixture, both report the five declarations
Staticcheck marks. Probes of both tools show where they differ. The Glippy
rule also reports:

- package-level variables, which Staticcheck leaves alone because an explicit
  type can help godoc readers;
- blank identifiers such as `var _ int = f()`;
- unqualified named untyped constants such as `var a int = Y`, where
  Staticcheck notes that the explicit type may aid readability; a qualified
  one such as `math.Pi` is reported by neither;
- untyped comparison and shift results such as `var ok bool = a == b` and
  `var n int = 1 << s`;
- the default type spelled through an alias or a predeclared alias, such as
  `var c Count = 1` with `type Count = int`, or `var r int32 = 'a'`; and
- packages that import `syscall` or `unsafe`, which Staticcheck skips as
  low-level code.

It does not report two kinds that Staticcheck does:

- a spec with several names, such as `var a, b int = 1, 2`; and
- typed constant expressions other than a literal, an unqualified constant
  name, or a conversion, such as `var d time.Duration = time.Second`,
  `5 * time.Second`, `X + 1` for a typed constant `X`, or `len("abc")`.

Specs inside `var ( ... )` are checked one by one in both tools. These
differences are listed in the rule's documentation and known limitations, and
fixtures pin Staticcheck's own files and these probes. The rule stays in
`pedantic`, the opt-in strictest profile: Staticcheck itself leaves ST1023
off by default, and the wider reach adds no noise to curated defaults.
Aligning the two remaining gaps would change an existing rule's findings, so
it is left to the parity harness to decide.

## SA3000: TestMain Without os.Exit

SA3000 reports a `TestMain` that calls `m.Run` but not `os.Exit`. Since Go
1.15, the testing package exits with `m.Run`'s result automatically when
`TestMain` returns, and Staticcheck itself skips the check from Go 1.15 on, so
it describes a bug that no supported toolchain has. Glippy supports only Go
1.25 and later, so SA3000 is not applicable and is not ported.
