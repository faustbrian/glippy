#!/bin/sh
# Installs a pre-push stub in the shared Git directory. The stub runs the
# .githooks/pre-push of the worktree being pushed from, so each worktree
# checks with its own version of the hook. It leaves core.hooksPath alone,
# so a global hooks path that dispatches to repository hooks keeps working.

set -eu

common_dir=$(git rev-parse --path-format=absolute --git-common-dir)
hook=$common_dir/hooks/pre-push
mkdir -p "$common_dir/hooks"
# Earlier installs linked the hook; the stub replaces the link.
if [ -L "$hook" ]; then
    rm "$hook"
elif [ -e "$hook" ] && ! grep -q '^# glippy pre-push stub$' "$hook" 2>/dev/null; then
    backup=$hook.backup.$(date +%Y%m%d%H%M%S)
    mv "$hook" "$backup"
    echo "moved the existing hook to $backup"
fi

stub=$(mktemp "$common_dir/hooks/pre-push.XXXXXX")
cat > "$stub" <<'EOF'
#!/bin/sh
# glippy pre-push stub
# Written by scripts/install-hooks.sh. It runs the pushing worktree's own
# .githooks/pre-push, so each worktree checks with its own version.
root=$(git rev-parse --show-toplevel) || exit 1
hook=$root/.githooks/pre-push
if [ -x "$hook" ]; then
    exec "$hook" "$@"
fi
echo "pre-push: warning: $hook is missing; skipping glippy's fmt and lint checks" >&2
exit 0
EOF
chmod 755 "$stub"
mv "$stub" "$hook"
echo "installed the pre-push stub at $hook"
