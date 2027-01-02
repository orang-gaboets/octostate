#!/usr/bin/env bash
set -euo pipefail

# Isolate hosted mutation-testing execution from trusted tooling and results.
# The unprivileged user can write only the tested checkout and a scratch
# results directory. Trusted scripts, the Gremlins binary, and the protected
# results directory stay owned by the runner user.

readonly DEFAULT_ISOLATE_USER='octostate-mut'

usage() {
  echo "usage: $0 prepare|run|collect|cleanup|restore-checkout|install-go-wrapper|check-boundary" >&2
  exit 2
}

die() {
  echo "mutation-isolate: $*" >&2
  exit 1
}

isolate_user() {
  printf '%s\n' "${MUTATION_ISOLATE_USER:-$DEFAULT_ISOLATE_USER}"
}

require_root_helper() {
  if [ "$(id -u)" -eq 0 ]; then
    return
  fi
  command -v sudo >/dev/null 2>&1 || die 'sudo is required to isolate tested code'
  sudo -n true >/dev/null 2>&1 || die 'passwordless sudo is required to isolate tested code'
}

as_root() {
  if [ "$(id -u)" -eq 0 ]; then
    "$@"
  else
    sudo -n "$@"
  fi
}

as_user() {
  local user=$1
  shift
  if [ "$(id -u)" -eq 0 ]; then
    runuser -u "$user" -- "$@"
  else
    sudo -n -u "$user" -- "$@"
  fi
}

require_path() {
  local name=$1
  local value=${!name:-}
  [ -n "$value" ] || die "$name is required"
}

ensure_user() {
  local user=$1
  if id "$user" >/dev/null 2>&1; then
    return
  fi
  as_root useradd --system --no-create-home --shell /usr/sbin/nologin "$user"
}

allow_traverse() {
  local path=$1
  local parent
  parent=$(dirname -- "$path")
  while [ "$parent" != / ] && [ "$parent" != . ]; do
    as_root chmod a+x "$parent"
    parent=$(dirname -- "$parent")
  done
}

protect_tree() {
  local path=$1
  [ -e "$path" ] || die "protected path is missing: $path"
  as_root chown -R "$(id -u):$(id -g)" "$path"
  as_root chmod -R go-w "$path"
  as_root chmod -R a-w "$path"
  if [ -d "$path" ]; then
    as_root find "$path" -type d -exec chmod a+rx {} +
    as_root find "$path" -type f -exec chmod a+r {} +
    as_root find "$path" -type f -perm -u+x -exec chmod a+x {} +
  else
    as_root chmod a+rx "$path"
  fi
}

prepare() {
  local user
  user=$(isolate_user)
  require_root_helper
  require_path MUTATION_ISOLATE_TRUSTED
  require_path MUTATION_ISOLATE_TESTED
  require_path MUTATION_ISOLATE_TOOL
  require_path MUTATION_ISOLATE_SCRATCH
  require_path MUTATION_ISOLATE_PROTECTED
  require_path MUTATION_ISOLATE_WORK

  ensure_user "$user"
  mkdir -p "$MUTATION_ISOLATE_SCRATCH" "$MUTATION_ISOLATE_PROTECTED" "$MUTATION_ISOLATE_WORK"
  allow_traverse "$MUTATION_ISOLATE_TRUSTED"
  allow_traverse "$MUTATION_ISOLATE_TESTED"
  allow_traverse "$MUTATION_ISOLATE_TOOL"
  allow_traverse "$MUTATION_ISOLATE_SCRATCH"
  allow_traverse "$MUTATION_ISOLATE_PROTECTED"
  allow_traverse "$MUTATION_ISOLATE_WORK"
  as_root chown -R "$user:$user" "$MUTATION_ISOLATE_WORK"
  as_root chmod -R u+rwX,go+rX,go-w "$MUTATION_ISOLATE_WORK"
  protect_tree "$MUTATION_ISOLATE_TRUSTED"
  protect_tree "$MUTATION_ISOLATE_TOOL"
  as_root chown -R "$(id -u):$(id -g)" "$MUTATION_ISOLATE_TESTED"
  as_root chmod -R u+rwX,go+rX,go-w "$MUTATION_ISOLATE_TESTED"
  as_root chown -R "$(id -u):$(id -g)" "$MUTATION_ISOLATE_SCRATCH" "$MUTATION_ISOLATE_PROTECTED"
  as_root chmod 755 "$MUTATION_ISOLATE_SCRATCH" "$MUTATION_ISOLATE_PROTECTED"
  as_root chmod go-w "$MUTATION_ISOLATE_SCRATCH" "$MUTATION_ISOLATE_PROTECTED"
}

restore_checkout() {
  local tested expected
  require_path MUTATION_ISOLATE_TESTED
  require_path TESTED_SHA
  tested=$MUTATION_ISOLATE_TESTED
  expected=$TESTED_SHA

  git -C "$tested" rev-parse --verify "${expected}^{commit}" >/dev/null
  git -C "$tested" reset --hard "$expected"
  git -C "$tested" clean -ffdx
  [ "$(git -C "$tested" rev-parse HEAD)" = "$expected" ] \
    || die "tested checkout is not the pinned revision $expected"
  [ -z "$(git -C "$tested" status --porcelain)" ] \
    || die 'tested checkout is dirty after restore'
  as_root chown -R "$(id -u):$(id -g)" "$tested"
  as_root chmod -R u+rwX,go+rX,go-w "$tested"
}

install_go_wrapper() {
  local wrapper_dir real_go user
  require_path MUTATION_ISOLATE_SCRATCH
  user=$(isolate_user)
  wrapper_dir="$(dirname -- "$MUTATION_ISOLATE_SCRATCH")/go-wrapper"
  real_go=$(command -v go) || die 'go is required'
  mkdir -p "$wrapper_dir"
  cat >"$wrapper_dir/go" <<EOF
#!/usr/bin/env bash
set -euo pipefail
exec sudo -n -u "$user" -- "$real_go" "\$@"
EOF
  chmod 755 "$wrapper_dir/go"
  printf '%s\n' "$wrapper_dir"
}

run_isolated() {
  local user
  user=$(isolate_user)
  require_root_helper
  require_path MUTATION_ISOLATE_WORK
  [ "$#" -gt 0 ] || die 'run requires a command'

  as_user "$user" env -i \
    PATH="$PATH" \
    HOME="$MUTATION_ISOLATE_WORK" \
    TMPDIR="$MUTATION_ISOLATE_WORK" \
    LANG="${LANG:-C.UTF-8}" \
    GOPATH="$MUTATION_ISOLATE_WORK/gopath" \
    GOCACHE="$MUTATION_ISOLATE_WORK/gocache" \
    GOMODCACHE="$MUTATION_ISOLATE_WORK/gomodcache" \
    GOPROXY="${GOPROXY:-off}" \
    GONOPROXY="${GONOPROXY:-none}" \
    GOSUMDB="${GOSUMDB:-sum.golang.org}" \
    GOFLAGS="${GOFLAGS:-}" \
    GOTOOLCHAIN="${GOTOOLCHAIN:-local}" \
    MUTATION_DIFF_REPO="${MUTATION_DIFF_REPO:-}" \
    MUTATION_DIFF_TARGETS="${MUTATION_DIFF_TARGETS:-}" \
    MUTATION_DIFF_GREMLINS_BIN="${MUTATION_DIFF_GREMLINS_BIN:-}" \
    MUTATION_DIFF_RESULTS_DIR="${MUTATION_DIFF_RESULTS_DIR:-}" \
    MUTATION_DIFF_SKIP_BASELINE="${MUTATION_DIFF_SKIP_BASELINE:-}" \
    "$@"
}

kill_isolated_user() {
  local user
  user=$(isolate_user)
  if id "$user" >/dev/null 2>&1; then
    as_root pkill -9 -u "$user" >/dev/null 2>&1 || true
    sleep 0.2
    as_root pkill -9 -u "$user" >/dev/null 2>&1 || true
  fi
}

collect() {
  local scratch protected entry base
  require_path MUTATION_ISOLATE_SCRATCH
  require_path MUTATION_ISOLATE_PROTECTED
  scratch=$MUTATION_ISOLATE_SCRATCH
  protected=$MUTATION_ISOLATE_PROTECTED

  kill_isolated_user
  mkdir -p "$protected"
  find "$protected" -mindepth 1 -maxdepth 1 -exec rm -rf {} +

  shopt -s nullglob
  for entry in "$scratch"/*; do
    base=$(basename -- "$entry")
    if [ -L "$entry" ]; then
      die "refusing symlink in untrusted results: $base"
    fi
    if [ ! -f "$entry" ]; then
      die "refusing non-file in untrusted results: $base"
    fi
    case "$base" in
      manifest.tsv|*.json)
        cp --no-dereference -- "$entry" "$protected/$base"
        ;;
      *)
        die "unexpected untrusted result file: $base"
        ;;
    esac
  done
  shopt -u nullglob
}

cleanup() {
  kill_isolated_user
}

assert_unwritable() {
  local user=$1
  local path=$2
  if as_user "$user" test -w "$path"; then
    die "isolated user can write protected path: $path"
  fi
  if printf 'tamper\n' | as_user "$user" tee "$path" >/dev/null 2>&1; then
    die "isolated user wrote protected path: $path"
  fi
}

check_boundary() {
  local user root trusted tested tool scratch protected work
  require_root_helper
  user="octostate-mut-test-$$"
  root=$(mktemp -d)
  trusted="$root/trusted"
  tested="$root/tested"
  tool="$root/tool"
  scratch="$root/scratch"
  protected="$root/protected"
  work="$root/work"
  mkdir -p "$trusted" "$tested" "$tool" "$scratch" "$protected" "$work"
  printf 'trusted-script\n' >"$trusted/mutation-testing.sh"
  printf 'tool-binary\n' >"$tool/gremlins"
  chmod 755 "$tool/gremlins"
  printf 'tested\n' >"$tested/file.go"
  printf 'protected\n' >"$protected/manifest.tsv"

  MUTATION_ISOLATE_USER="$user" \
    MUTATION_ISOLATE_TRUSTED="$trusted" \
    MUTATION_ISOLATE_TESTED="$tested" \
    MUTATION_ISOLATE_TOOL="$tool" \
    MUTATION_ISOLATE_SCRATCH="$scratch" \
    MUTATION_ISOLATE_PROTECTED="$protected" \
    MUTATION_ISOLATE_WORK="$work" \
    prepare

  printf 'original-report\n' >"$scratch/plan.json"
  assert_unwritable "$user" "$trusted/mutation-testing.sh"
  assert_unwritable "$user" "$tool/gremlins"
  assert_unwritable "$user" "$protected/manifest.tsv"
  assert_unwritable "$user" "$scratch/plan.json"
  assert_unwritable "$user" "$tested/file.go"

  printf 'cache\n' | as_user "$user" tee "$work/ok.txt" >/dev/null \
    || die 'isolated user could not write the isolated work directory'

  grep -Fx 'trusted-script' "$trusted/mutation-testing.sh" >/dev/null \
    || die 'trusted script changed during isolation check'
  grep -Fx 'tool-binary' "$tool/gremlins" >/dev/null \
    || die 'tool binary changed during isolation check'
  grep -Fx 'protected' "$protected/manifest.tsv" >/dev/null \
    || die 'protected results changed during isolation check'
  grep -Fx 'original-report' "$scratch/plan.json" >/dev/null \
    || die 'original mutation report changed during isolation check'
  grep -Fx 'tested' "$tested/file.go" >/dev/null \
    || die 'tested checkout changed during isolation check'

  MUTATION_ISOLATE_USER="$user" cleanup
  as_root userdel "$user" >/dev/null 2>&1 || true
  as_root chmod -R u+w "$root"
  as_root rm -rf "$root"
  printf 'mutation isolation boundary check passed\n'
}

main() {
  local command=${1:-}
  case "$command" in
    prepare)
      prepare
      ;;
    run)
      shift
      run_isolated "$@"
      ;;
    collect)
      collect
      ;;
    cleanup)
      cleanup
      ;;
    restore-checkout)
      restore_checkout
      ;;
    install-go-wrapper)
      install_go_wrapper
      ;;
    check-boundary)
      check_boundary
      ;;
    *)
      usage
      ;;
  esac
}

main "$@"
