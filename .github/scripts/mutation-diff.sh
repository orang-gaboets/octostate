#!/usr/bin/env bash
set -euo pipefail

# Diff-scoped Gremlins runner shared by the local maintainer workflow and the
# manually triggered hosted mutation-testing job. Local invocation matches the
# documented command in docs/maintainers/development.md.

readonly PINNED_GREMLINS_MODULE='github.com/go-gremlins/gremlins/cmd/gremlins@v0.6.0'
readonly ALL_PACKAGES=(
  pkg/gitops/plan
  pkg/gitops/diff
  pkg/gitops/apply
  internal/teamorigin
)

usage() {
  echo "usage: $0 [base-ref]" >&2
  exit 2
}

die() {
  echo "mutation-diff: $*" >&2
  exit 1
}

repo_root=''
base=''
results=''
gremlins_bin=''
gremlins_config=''
tool_dir=''
owns_tool_dir=0

cleanup() {
  if [ "$owns_tool_dir" -eq 1 ] && [ -n "$tool_dir" ]; then
    rm -rf "$tool_dir"
  fi
}
trap cleanup EXIT

unset_token_vars() {
  unset OCTOSTATE_GITHUB_TOKEN GH_TOKEN GITHUB_TOKEN
}

unset_gremlins_vars() {
  local name
  for name in ${!GREMLINS_@}; do
    unset "$name"
  done
}

resolve_repo_root() {
  if [ -n "${MUTATION_DIFF_REPO:-}" ]; then
    repo_root=$(cd -- "$MUTATION_DIFF_REPO" && pwd)
  else
    repo_root=$(git rev-parse --show-toplevel)
  fi
}

resolve_targets() {
  local requested=${MUTATION_DIFF_TARGETS:-all-four}
  case "$requested" in
    all-four|'')
      printf '%s\n' "${ALL_PACKAGES[@]}"
      ;;
    pkg/gitops/plan|pkg/gitops/diff|pkg/gitops/apply|internal/teamorigin)
      printf '%s\n' "$requested"
      ;;
    *)
      die "unsupported targets: $requested"
      ;;
  esac
}

write_gremlins_config() {
  gremlins_config="$tool_dir/gremlins.yaml"
  cat > "$gremlins_config" <<'EOF'
unleash:
  workers: 2
  test-cpu: 0
  timeout-coefficient: 30
EOF
}

install_gremlins() {
  if [ -n "${MUTATION_DIFF_GREMLINS_BIN:-}" ]; then
    gremlins_bin=$MUTATION_DIFF_GREMLINS_BIN
    [ -x "$gremlins_bin" ] || die "gremlins binary is not executable: $gremlins_bin"
    tool_dir=$(mktemp -d)
    owns_tool_dir=1
    write_gremlins_config
    return
  fi

  tool_dir=$(mktemp -d)
  owns_tool_dir=1
  write_gremlins_config
  GOBIN="$tool_dir" go install "$PINNED_GREMLINS_MODULE"
  gremlins_bin="$tool_dir/gremlins"
  [ -x "$gremlins_bin" ] || die 'gremlins install did not produce an executable'
}

run_baseline() {
  if [ "${MUTATION_DIFF_SKIP_BASELINE:-0}" = 1 ]; then
    return
  fi

  env -u OCTOSTATE_GITHUB_TOKEN -u GH_TOKEN -u GITHUB_TOKEN GOPROXY=off \
    GONOPROXY=none go test -count=1 ./pkg/gitops/plan ./pkg/gitops/diff ./pkg/gitops/apply ./internal/teamorigin
}

prepare_results_dir() {
  if [ -n "${MUTATION_DIFF_RESULTS_DIR:-}" ]; then
    results=$MUTATION_DIFF_RESULTS_DIR
    mkdir -p "$results"
    if ( shopt -s nullglob dotglob; entries=("$results"/*); ((${#entries[@]} > 0)) ); then
      die "results directory must be empty: $results"
    fi
  else
    results=$(mktemp -d)
  fi
  : >"$results/manifest.tsv"
}

record_manifest() {
  local package=$1
  local status=$2
  local json_name=${3:-}
  printf '%s\t%s\t%s\n' "$package" "$status" "$json_name" >>"$results/manifest.tsv"
}

package_has_diff() {
  local package=$1
  local diff_status=0

  if git diff --quiet --merge-base "$base" -- "$package"; then
    return 1
  else
    diff_status=$?
    if [ "$diff_status" -ne 1 ]; then
      exit "$diff_status"
    fi
  fi
  return 0
}

run_package() {
  local package=$1
  local name=${package##*/}
  local json_name="$name.json"

  if [ ! -d "$package" ]; then
    die "package directory is missing: $package"
  fi

  if ! package_has_diff "$package"; then
    printf 'Skipping %s: no changes against %s\n' "$package" "$base"
    record_manifest "$package" skipped
    return
  fi

  rm -f "$results/$json_name"
  (
    cd "$package"
    "$gremlins_bin" unleash --config "$gremlins_config" --dry-run \
      --diff "$base" "$PWD"
    "$gremlins_bin" unleash --config "$gremlins_config" --diff "$base" \
      --output "$results/$json_name" "$PWD"
  )
  if [ -f "$results/$json_name" ]; then
    record_manifest "$package" ran "$json_name"
  else
    # Gremlins v0.6.0 writes no JSON when it found no mutants.
    record_manifest "$package" empty
  fi
}

main() {
  if [ "${1:-}" = '-h' ] || [ "${1:-}" = '--help' ]; then
    usage
  fi
  if [ "$#" -gt 1 ]; then
    usage
  fi

  unset_token_vars
  unset_gremlins_vars
  resolve_repo_root
  cd "$repo_root"

  base=${1:-${MUTATION_DIFF_BASE:-origin/main}}
  [ -n "$base" ] || die 'base ref is required'

  install_gremlins
  run_baseline

  prepare_results_dir
  export GOPROXY=off GONOPROXY=none GOMAXPROCS=1

  # v0.6.0 needs package-relative paths and separate zero-context hunks to scan
  # every changed line. Keep these Git settings in the environment rather than
  # shared Git config.
  export GIT_CONFIG_COUNT=3
  export GIT_CONFIG_KEY_0=diff.relative
  export GIT_CONFIG_VALUE_0=true
  export GIT_CONFIG_KEY_1=diff.context
  export GIT_CONFIG_VALUE_1=0
  export GIT_CONFIG_KEY_2=diff.interHunkContext
  export GIT_CONFIG_VALUE_2=0

  local requested=${MUTATION_DIFF_TARGETS:-all-four}
  case "$requested" in
    all-four|''|pkg/gitops/plan|pkg/gitops/diff|pkg/gitops/apply|internal/teamorigin)
      ;;
    *)
      die "unsupported targets: $requested"
      ;;
  esac

  local package
  while IFS= read -r package; do
    run_package "$package"
  done < <(resolve_targets)

  printf 'Gremlins results: %s\n' "$results"
}

main "$@"
