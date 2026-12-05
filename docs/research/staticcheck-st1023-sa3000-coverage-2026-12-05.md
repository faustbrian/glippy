# Staticcheck ST1023 And SA3000 Coverage, 2026-12-05

Two checks from DEVELOP-6525 need no new rule. This record maps them for
the [Staticcheck catch-up queue](../rule-roadmap.md#staticcheck-catch-up-queue).

## ST1023: Redundant Type In Variable Declaration

`redundant-type-declaration`, in the `pedantic` preset with a safe fix,
already reports a variable declaration whose explicit type is identical to
the type Go infers from its initializer, such as `var b int = 1`. It now
cites ST1023 in its documentation.

On Staticcheck's ST1023 fixture, both report the five declarations
Staticcheck marks. The Glippy rule reports more, on purpose:

- package-level variables, which Staticcheck leaves alone because an explicit
  type can help godoc readers;
- blank identifiers such as `var _ int = f()`;
- named untyped constants such as `var a int = Y`, which Staticcheck treats as
  types that aid readability; and
- packages that import `syscall` or `unsafe`, which Staticcheck skips as
  low-level code.

It reports fewer in one case: a declaration with several variables, such as
`var a, b int = 1, 2`, which Staticcheck reports. These differences are
documented as known limitations and in the rule documentation, and a fixture
runs Staticcheck's file and pins the Glippy result. The rule stays in
`pedantic`, the opt-in strictest profile, so its wider reach adds no noise to
curated defaults.

## SA3000: TestMain Without os.Exit

SA3000 reports a `TestMain` that does not call `os.Exit`. Since Go 1.15,
`testing.M.Run`'s result is passed to `os.Exit` automatically when
`TestMain` returns, so the check describes a bug that no supported toolchain
has. Glippy supports only Go 1.25 and later, so SA3000 is not applicable and
is not ported.
