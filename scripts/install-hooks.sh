#!/bin/sh
# Links the repository's pre-push hook into the shared Git directory, so
# every worktree of this clone uses it. It leaves core.hooksPath alone, so
# a global hooks path that dispatches to repository hooks keeps working.

set -eu

common_dir=$(git rev-parse --path-format=absolute --git-common-dir)
mkdir -p "$common_dir/hooks"
ln -sfn ../../.githooks/pre-push "$common_dir/hooks/pre-push"
echo "installed $common_dir/hooks/pre-push -> ../../.githooks/pre-push"
if [ ! -x "$common_dir/hooks/pre-push" ]; then
    echo "warning: the link does not resolve yet; check out a commit with .githooks/pre-push in the main worktree" >&2
fi
