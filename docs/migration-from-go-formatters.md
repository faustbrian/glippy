# Migrating From gofmt, gofumpt, goimports, Or golines

Glippy is not a post-processing step for another Go formatter. A repository that
adopts Glippy must make it the sole formatting authority for the selected files.
Running gofmt, gofumpt, goimports, or golines after Glippy can create permanent formatting
churn.

Install a tagged release from GitHub Releases or with `go install`, as the
[setup guide](setup.md#1-install-a-pinned-version) describes. Untagged
commits are not supported.

## Why The Outputs Differ

Glippy deliberately does not promise a product-wide gofmt fixed point. The
currently recorded divergence classes are:

1. width-aware layouts that gofmt flattens;
2. retained import spec order that gofmt sorts;
3. preserved numeric literal spelling that gofmt normalizes;
4. preserved redundant parentheses that gofmt removes;
5. structural indentation without gofmt-style tabular alignment; and
6. preserved explicit versus implicit empty-statement spelling that gofmt
   normalizes.

Gofumpt adds policy beyond gofmt, and golines rewrites long lines around a
gofmt-compatible pipeline. They therefore cannot stay in place after a
Glippy migration either. The [formatter rules](formatter-rules.md) document
Glippy's output. Maintainer detail: the compatibility decision is recorded in
[ADR 0004](../internal-docs/decisions/0004-gofmt-compatibility.md).

## Replacing goimports

Glippy does not manage imports. `glippy fmt` keeps import groups, their order,
aliases, and comments exactly as written. It does not add missing imports,
remove unused ones, or sort imports within a group, all of which goimports
does.

What Glippy does offer:

- The opt-in [`import-grouping`](lint-rules.md#import-grouping) rule reports
  imports that mix the standard library with other packages in one group, or
  put the standard-library group after others. Its `local-prefixes` option adds
  a last group for your own module, like `goimports -local`. It reports only;
  it does not move imports.
- When `glippy lint --fix` or an editor quick fix needs a new import, the fix
  adds it, and it removes an import the fix leaves unused. This covers only
  the imports a fix touches.

goimports also rewrites the whole file with gofmt layout, so it cannot run as
a formatter or CI check beside Glippy. To keep goimports-style import
management, use your editor's organize-imports action, such as gopls
`source.organizeImports`, which edits only the import block, and let Glippy
format the file. A missing or unused import is a compile error that
`go build` and `go vet` already report.

## Rehearse Without Mutation

Install the Glippy release you will adopt, then inspect the repository from
its root:

```sh
glippy fmt --check .
glippy fmt --diff .
```

Both commands are non-mutating. `--check` establishes whether any selected
file differs; `--diff` provides the reviewable proposed output. Resolve source,
configuration, generated-file, symlink, or internal errors before considering
the result an adoption diff.

## Rehearse Writes In A Disposable Copy

Create a disposable copy at a pinned repository revision. Select only explicit
paths whose generated-file policy and ownership have been reviewed. Start with
one non-generated module or package boundary rather than an entire repository:

```sh
glippy fmt --write ./path/to/non-generated/package
glippy fmt --check ./path/to/non-generated/package
```

The second command must report no differences. Do not weaken generated-file or
symlink refusal merely to obtain a full-tree result. Expand the selection only
after every newly included path has been classified.

Run the migrated repository's own verification against that same disposable
copy. The exact gates are repository-specific, but should include its tests,
race tests where supported, analyzers, builds, module-metadata checks, and
generator or generated-artifact checks. Passing those gates supports only the
behavior they exercise; it does not establish that the formatting diff is
acceptable.

Run the previous formatter in its non-mutating check mode over the migrated
copy. Differences are expected when the migration reaches one of Glippy's
documented divergence classes. Treat that result as proof of a workflow
conflict to remove at cutover, not as a reason to run both formatters.

Have an owner review the complete dedicated formatting-only diff. Do not mix
semantic changes, generated updates, or unrelated cleanup into the migration
change. Large mechanical diffs still require human review for comment
placement, readable wrapping, and repository-specific source conventions.

## Cut Over

Apply these changes together so the repository has one formatter authority:

1. replace gofmt, gofumpt, goimports, and golines checks in continuous integration and
   pre-commit hooks with the pinned Glippy command;
2. configure editors to use Glippy's stdin/stdout interface;
3. disable secondary LSP or editor formatting passes; and
4. land the formatter configuration, workflow changes, and formatting-only
   source diff as one coordinated migration.

The [editor integration guide](editor-integration.md) documents the supported
stdin/stdout contract and examples. The
[CI and pre-commit guide](ci-and-precommit.md) provides a pinned development
workflow and the non-mutating gate contract.

## Roll Back

Keep the migration as one formatter-only mechanical change so it can be
reverted coherently. A rollback must restore the previous formatter's CI,
hooks, and editor authority together with the previous source layout. Do not
leave Glippy-formatted source under a gofmt, gofumpt, or golines gate.
