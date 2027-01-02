#!/usr/bin/env bash
set -euo pipefail

script_dir=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
repo_root=$(cd -- "$script_dir/../.." && pwd)
test_root=$(mktemp -d)
trap 'rm -rf "$test_root"' EXIT

fail() {
  echo "FAIL: $1" >&2
  exit 1
}

assert_status() {
  local case_name=$1
  local expected=$2
  local actual=$3
  if [ "$actual" -ne "$expected" ]; then
    echo "case $case_name: expected status $expected, got $actual" >&2
    cat "$test_root/stderr" >&2 || true
    cat "$test_root/stdout" >&2 || true
    exit 1
  fi
}

assert_contains() {
  local needle=$1
  local file=$2
  grep -F -- "$needle" "$file" >/dev/null || {
    echo "expected $file to contain: $needle" >&2
    cat "$file" >&2 || true
    exit 1
  }
}

assert_not_contains() {
  local needle=$1
  local file=$2
  if grep -F -- "$needle" "$file" >/dev/null; then
    echo "did not expect $file to contain: $needle" >&2
    cat "$file" >&2 || true
    exit 1
  fi
}

run_cmd() {
  set +e
  "$@" >"$test_root/stdout" 2>"$test_root/stderr"
  last_status=$?
  set -e
}

init_repo() {
  local repo_dir=$1
  mkdir -p "$repo_dir"
  git init -b main "$repo_dir" >/dev/null
  git -C "$repo_dir" config user.name "Octostate Test"
  git -C "$repo_dir" config user.email "test@example.com"
}

commit_file() {
  local repo_dir=$1
  local file_name=$2
  local file_content=$3
  mkdir -p "$(dirname -- "$repo_dir/$file_name")"
  printf '%s\n' "$file_content" >"$repo_dir/$file_name"
  git -C "$repo_dir" add "$file_name"
  git -C "$repo_dir" commit -m "$file_name" >/dev/null
  git -C "$repo_dir" rev-parse HEAD
}

# --- input validation -------------------------------------------------------

run_cmd env TESTED_SHA=71e9ff5b4627fab5a9691bc3dd6b076ffa7ea8c7 \
  BASE_SHA=7c84699e7f4194195f4cc6ad898c105e22542abb \
  TARGETS=pkg/gitops/plan \
  bash "$script_dir/mutation-testing.sh" validate-inputs
assert_status valid_inputs 0 "$last_status"

run_cmd env TESTED_SHA=71e9ff5 BASE_SHA=7c84699e7f4194195f4cc6ad898c105e22542abb \
  TARGETS=pkg/gitops/plan \
  bash "$script_dir/mutation-testing.sh" validate-inputs
assert_status short_tested_sha 1 "$last_status"
assert_contains 'tested_sha must be a full 40-character lowercase hex commit SHA' "$test_root/stderr"

run_cmd env TESTED_SHA=71E9FF5B4627FAB5A9691BC3DD6B076FFA7EA8C7 \
  BASE_SHA=7c84699e7f4194195f4cc6ad898c105e22542abb \
  TARGETS=pkg/gitops/plan \
  bash "$script_dir/mutation-testing.sh" validate-inputs
assert_status uppercase_sha 1 "$last_status"

run_cmd env TESTED_SHA=71e9ff5b4627fab5a9691bc3dd6b076ffa7ea8c7 \
  BASE_SHA=7c84699e7f4194195f4cc6ad898c105e22542abb \
  TARGETS=pkg/gitops/plan/extra \
  bash "$script_dir/mutation-testing.sh" validate-inputs
assert_status invalid_target 1 "$last_status"
assert_contains 'targets must be one of:' "$test_root/stderr"

run_cmd env TESTED_SHA=71e9ff5b4627fab5a9691bc3dd6b076ffa7ea8c7 \
  BASE_SHA=not-a-sha \
  TARGETS=all-four \
  bash "$script_dir/mutation-testing.sh" validate-inputs
assert_status invalid_base_sha 1 "$last_status"

# --- trusted history --------------------------------------------------------

origin_repo="$test_root/origin.git"
work_repo="$test_root/work"
clone_repo="$test_root/clone"
mkdir -p "$origin_repo"
git init --bare -b main "$origin_repo" >/dev/null

init_repo "$work_repo"
main_sha=$(commit_file "$work_repo" README.md main)
git -C "$work_repo" remote add origin "$origin_repo"
git -C "$work_repo" push -u origin main >/dev/null
git -C "$origin_repo" symbolic-ref HEAD refs/heads/main

git -C "$work_repo" checkout -b unreviewed >/dev/null
unreviewed_sha=$(commit_file "$work_repo" unreviewed.txt unreviewed)
git -C "$work_repo" push -u origin unreviewed >/dev/null

git -C "$work_repo" checkout main >/dev/null
git -C "$work_repo" checkout -b historical-only >/dev/null
historical_sha=$(commit_file "$work_repo" historical.txt historical)
git -C "$work_repo" push origin historical-only >/dev/null
git -C "$origin_repo" update-ref -d refs/heads/historical-only

orphan_repo="$test_root/orphan"
init_repo "$orphan_repo"
orphan_sha=$(commit_file "$orphan_repo" orphan.txt orphan)

git clone "$origin_repo" "$clone_repo" >/dev/null
git -C "$clone_repo" fetch origin '+refs/heads/*:refs/remotes/origin/*' >/dev/null
git -C "$work_repo" push "$clone_repo" "$historical_sha":refs/tmp/historical >/dev/null
git -C "$clone_repo" fetch "$orphan_repo" HEAD:refs/tmp/orphan >/dev/null

run_verify() {
  local tested=$1
  local base=$2
  local targets=$3
  set +e
  (
    cd "$clone_repo"
    MUTATION_TESTING_FETCH=0 \
      TESTED_SHA="$tested" BASE_SHA="$base" TARGETS="$targets" \
      bash "$script_dir/mutation-testing.sh" verify-revisions
  ) >"$test_root/stdout" 2>"$test_root/stderr"
  last_status=$?
  set -e
}

run_verify "$main_sha" "$main_sha" all-four
assert_status main_history 0 "$last_status"

run_verify "$unreviewed_sha" "$main_sha" pkg/gitops/plan
assert_status unauthorized_same_repo_branch 1 "$last_status"
assert_contains 'not on trusted repository history' "$test_root/stderr"

reviewed_allowlist="$test_root/reviewed-shas.txt"
printf '%s\n' "$historical_sha" >"$reviewed_allowlist"
set +e
(
  cd "$clone_repo"
  MUTATION_TESTING_FETCH=0 \
    MUTATION_TESTING_REVIEWED_SHAS_FILE="$reviewed_allowlist" \
    TESTED_SHA="$historical_sha" BASE_SHA="$main_sha" TARGETS=pkg/gitops/plan \
    bash "$script_dir/mutation-testing.sh" verify-revisions
) >"$test_root/stdout" 2>"$test_root/stderr"
last_status=$?
set -e
assert_status authorized_historical_sha 0 "$last_status"

run_verify "$orphan_sha" "$main_sha" pkg/gitops/plan
assert_status untrusted_fetchable_commit 1 "$last_status"
assert_contains 'not on trusted repository history' "$test_root/stderr"

missing_sha=aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa
run_verify "$missing_sha" "$main_sha" pkg/gitops/plan
assert_status missing_commit 1 "$last_status"
assert_contains 'tested commit is not present' "$test_root/stderr"

# --- result classification --------------------------------------------------

write_report() {
  local path=$1
  local body=$2
  printf '%s\n' "$body" >"$path"
}

classify_dir="$test_root/classify"
mkdir -p "$classify_dir"

printf 'pkg/gitops/plan\tskipped\t\n' >"$classify_dir/manifest.tsv"
run_cmd env MUTATION_TESTING_RESULTS_DIR="$classify_dir" TARGETS=pkg/gitops/plan \
  bash "$script_dir/mutation-testing.sh" classify
assert_status empty_skipped 0 "$last_status"
assert_contains 'empty run, no mutation-testing evidence' "$test_root/stdout"
assert_contains '::notice::empty run, no mutation-testing evidence' "$test_root/stdout"

printf 'pkg/gitops/plan\tempty\t\n' >"$classify_dir/manifest.tsv"
run_cmd env MUTATION_TESTING_RESULTS_DIR="$classify_dir" TARGETS=pkg/gitops/plan \
  bash "$script_dir/mutation-testing.sh" classify
assert_status empty_no_mutants 0 "$last_status"
assert_contains 'empty run, no mutation-testing evidence' "$test_root/stdout"

write_report "$classify_dir/plan.json" '{
  "go_module": "github.com/orang-gaboets/octostate",
  "files": [
    {
      "file_name": "plan.go",
      "mutations": [
        {"line": 10, "column": 2, "type": "CONDITIONALS_NEGATION", "status": "KILLED"},
        {"line": 22, "column": 4, "type": "CONDITIONALS_BOUNDARY", "status": "LIVED"},
        {"line": 30, "column": 1, "type": "INVERT_NEGATIVES", "status": "NOT COVERED"},
        {"line": 40, "column": 1, "type": "ARITHMETIC_BASE", "status": "NOT VIABLE"},
        {"line": 50, "column": 1, "type": "INCREMENT_DECREMENT", "status": "TIMED OUT"}
      ]
    }
  ]
}'
printf 'pkg/gitops/plan\tran\tplan.json\n' >"$classify_dir/manifest.tsv"
run_cmd env MUTATION_TESTING_RESULTS_DIR="$classify_dir" TARGETS=pkg/gitops/plan \
  bash "$script_dir/mutation-testing.sh" classify
assert_status nonempty_run 0 "$last_status"
assert_contains 'Process-level KILLED' "$test_root/stdout"
assert_contains 'not automatically a verified assertion failure' "$test_root/stdout"
assert_contains '| 5 | 1 | 1 | 1 | 1 | 1 |' "$test_root/stdout"
assert_contains '::warning file=pkg/gitops/plan/plan.go,line=22,title=Lived mutant::' "$test_root/stdout"
assert_not_contains 'empty run, no mutation-testing evidence' "$test_root/stdout"
assert_not_contains '::error::' "$test_root/stdout"

printf 'pkg/gitops/plan\tran\tplan.json\n' >"$classify_dir/manifest.tsv"
printf 'not-json\n' >"$classify_dir/plan.json"
run_cmd env MUTATION_TESTING_RESULTS_DIR="$classify_dir" TARGETS=pkg/gitops/plan \
  bash "$script_dir/mutation-testing.sh" classify
assert_status malformed_json 1 "$last_status"
assert_contains 'malformed Gremlins JSON' "$test_root/stderr"

printf 'pkg/gitops/plan\tran\tplan.json\n' >"$classify_dir/manifest.tsv"
rm -f "$classify_dir/plan.json"
run_cmd env MUTATION_TESTING_RESULTS_DIR="$classify_dir" TARGETS=pkg/gitops/plan \
  bash "$script_dir/mutation-testing.sh" classify
assert_status missing_json 1 "$last_status"
assert_contains 'missing Gremlins JSON' "$test_root/stderr"

rm -f "$classify_dir/manifest.tsv"
run_cmd env MUTATION_TESTING_RESULTS_DIR="$classify_dir" TARGETS=pkg/gitops/plan \
  bash "$script_dir/mutation-testing.sh" classify
assert_status missing_manifest 1 "$last_status"
assert_contains 'results manifest is missing' "$test_root/stderr"

write_report "$classify_dir/plan.json" '{
  "go_module": "github.com/orang-gaboets/octostate",
  "files": [
    {
      "file_name": "plan.go",
      "mutations": [
        {"line": 10, "column": 2, "type": "CONDITIONALS_NEGATION", "status": "UNKNOWN"}
      ]
    }
  ]
}'
printf 'pkg/gitops/plan\tran\tplan.json\n' >"$classify_dir/manifest.tsv"
run_cmd env MUTATION_TESTING_RESULTS_DIR="$classify_dir" TARGETS=pkg/gitops/plan \
  bash "$script_dir/mutation-testing.sh" classify
assert_status unknown_status 1 "$last_status"
assert_contains 'malformed Gremlins JSON' "$test_root/stderr"
assert_not_contains 'empty run, no mutation-testing evidence' "$test_root/stdout"

: >"$classify_dir/manifest.tsv"
run_cmd env MUTATION_TESTING_RESULTS_DIR="$classify_dir" TARGETS=pkg/gitops/plan \
  bash "$script_dir/mutation-testing.sh" classify
assert_status empty_manifest 1 "$last_status"
assert_not_contains 'empty run, no mutation-testing evidence' "$test_root/stdout"

write_report "$classify_dir/plan.json" '{
  "go_module": "github.com/orang-gaboets/octostate",
  "files": [
    {
      "file_name": "plan.go",
      "mutations": [
        {"line": 10, "column": 2, "type": "CONDITIONALS_NEGATION", "status": "KILLED"}
      ]
    }
  ]
}'
write_report "$classify_dir/diff.json" '{
  "go_module": "github.com/orang-gaboets/octostate",
  "files": [
    {
      "file_name": "diff.go",
      "mutations": [
        {"line": 4, "column": 1, "type": "CONDITIONALS_BOUNDARY", "status": "LIVED"}
      ]
    }
  ]
}'
printf 'pkg/gitops/plan\tran\tplan.json\n' >"$classify_dir/manifest.tsv"
run_cmd env MUTATION_TESTING_RESULTS_DIR="$classify_dir" TARGETS=all-four \
  bash "$script_dir/mutation-testing.sh" classify
assert_status partial_manifest 1 "$last_status"
assert_not_contains 'Non-empty mutation run' "$test_root/stdout"

printf 'pkg/gitops/plan\tran\tplan.json\npkg/gitops/plan\tran\tplan.json\n' >"$classify_dir/manifest.tsv"
run_cmd env MUTATION_TESTING_RESULTS_DIR="$classify_dir" TARGETS=pkg/gitops/plan \
  bash "$script_dir/mutation-testing.sh" classify
assert_status duplicate_manifest_rows 1 "$last_status"

write_report "$classify_dir/plan.json" '{
  "go_module": "github.com/orang-gaboets/octostate",
  "files": [
    {
      "file_name": "plan.go",
      "mutations": [
        {"line": 22, "column": 4, "type": "CONDITIONALS_BOUNDARY", "status": "LIVED"}
      ]
    }
  ]
}'
printf 'pkg/gitops/plan\tran\tplan.json' >"$classify_dir/manifest.tsv"
run_cmd env MUTATION_TESTING_RESULTS_DIR="$classify_dir" TARGETS=pkg/gitops/plan \
  bash "$script_dir/mutation-testing.sh" classify
assert_status unterminated_nonempty_manifest 0 "$last_status"
assert_contains 'Non-empty mutation run: 1 selected, 1 lived' "$test_root/stdout"
assert_not_contains 'empty run, no mutation-testing evidence' "$test_root/stdout"

printf 'not-json\n' >"$classify_dir/plan.json"
printf 'pkg/gitops/plan\tran\tplan.json' >"$classify_dir/manifest.tsv"
run_cmd env MUTATION_TESTING_RESULTS_DIR="$classify_dir" TARGETS=pkg/gitops/plan \
  bash "$script_dir/mutation-testing.sh" classify
assert_status unterminated_malformed_manifest 1 "$last_status"
assert_contains 'malformed Gremlins JSON' "$test_root/stderr"
assert_not_contains 'empty run, no mutation-testing evidence' "$test_root/stdout"

run_cmd bash "$script_dir/mutation-testing.sh" record-incomplete 'mutation phase exceeded the 15-minute cap'
assert_status timeout_incomplete 1 "$last_status"
assert_contains 'mutation testing incomplete: mutation phase exceeded the 15-minute cap' "$test_root/stdout"
assert_contains 'did not produce mutation-testing evidence' "$test_root/stdout"

# --- mutation-diff offline stub --------------------------------------------

stub_repo="$test_root/stub-repo"
init_repo "$stub_repo"
base_sha=$(commit_file "$stub_repo" pkg/gitops/plan/plan.go 'package plan')
commit_file "$stub_repo" pkg/gitops/diff/diff.go 'package diff' >/dev/null
commit_file "$stub_repo" pkg/gitops/apply/apply.go 'package apply' >/dev/null
commit_file "$stub_repo" internal/teamorigin/origin.go 'package teamorigin' >/dev/null
commit_file "$stub_repo" pkg/gitops/plan/plan.go 'package plan // changed' >/dev/null

stub_bin="$test_root/stub-bin"
mkdir -p "$stub_bin"
cat >"$stub_bin/go" <<'EOF'
#!/usr/bin/env bash
set -euo pipefail
printf 'go %s\n' "$*" >>"${MUTATION_TEST_GO_LOG}"
printf 'OCTOSTATE_GITHUB_TOKEN=%s\n' "${OCTOSTATE_GITHUB_TOKEN-}" >>"${MUTATION_TEST_GO_LOG}"
printf 'GH_TOKEN=%s\n' "${GH_TOKEN-}" >>"${MUTATION_TEST_GO_LOG}"
printf 'GITHUB_TOKEN=%s\n' "${GITHUB_TOKEN-}" >>"${MUTATION_TEST_GO_LOG}"
if [ "${1:-}" = test ]; then
  if [ "${MUTATION_TEST_BASELINE_FAIL:-0}" = 1 ]; then
    echo 'baseline failed' >&2
    exit 1
  fi
  exit 0
fi
echo "unexpected go invocation: $*" >&2
exit 99
EOF
cat >"$stub_bin/gremlins" <<'EOF'
#!/usr/bin/env bash
set -euo pipefail
printf 'gremlins %s\n' "$*" >>"${MUTATION_TEST_GREMLINS_LOG}"
output=''
dry_run=0
while [ "$#" -gt 0 ]; do
  case "$1" in
    --dry-run) dry_run=1 ;;
    --output)
      shift
      output=$1
      ;;
  esac
  shift
done
if [ "$dry_run" -eq 1 ]; then
  exit 0
fi
if [ "${MUTATION_TEST_GREMLINS_FAIL:-0}" = 1 ]; then
  echo 'gremlins failed' >&2
  exit 1
fi
if [ -n "$output" ] && [ "${MUTATION_TEST_EMPTY_JSON:-0}" != 1 ]; then
  cat >"$output" <<'JSON'
{"go_module":"example","files":[{"file_name":"plan.go","mutations":[{"line":1,"column":1,"type":"CONDITIONALS_NEGATION","status":"LIVED"}]}]}
JSON
fi
EOF
chmod +x "$stub_bin/go" "$stub_bin/gremlins"

export MUTATION_TEST_GO_LOG="$test_root/go.log"
export MUTATION_TEST_GREMLINS_LOG="$test_root/gremlins.log"
: >"$MUTATION_TEST_GO_LOG"
: >"$MUTATION_TEST_GREMLINS_LOG"

results_dir="$test_root/stub-results"
run_cmd env PATH="$stub_bin:$PATH" \
  MUTATION_DIFF_REPO="$stub_repo" \
  MUTATION_DIFF_TARGETS=pkg/gitops/plan \
  MUTATION_DIFF_GREMLINS_BIN="$stub_bin/gremlins" \
  MUTATION_DIFF_RESULTS_DIR="$results_dir" \
  bash "$script_dir/mutation-diff.sh" "$base_sha"
assert_status stubbed_plan_run 0 "$last_status"
assert_contains 'Gremlins results:' "$test_root/stdout"
assert_contains $'pkg/gitops/plan\tran\tplan.json' "$results_dir/manifest.tsv"
assert_contains 'go test -count=1 ./pkg/gitops/plan ./pkg/gitops/diff ./pkg/gitops/apply ./internal/teamorigin' "$MUTATION_TEST_GO_LOG"
assert_contains '--dry-run' "$MUTATION_TEST_GREMLINS_LOG"

: >"$MUTATION_TEST_GO_LOG"
: >"$MUTATION_TEST_GREMLINS_LOG"
skip_results="$test_root/skip-results"
head_sha=$(git -C "$stub_repo" rev-parse HEAD)
run_cmd env PATH="$stub_bin:$PATH" \
  MUTATION_DIFF_REPO="$stub_repo" \
  MUTATION_DIFF_TARGETS=pkg/gitops/diff \
  MUTATION_DIFF_GREMLINS_BIN="$stub_bin/gremlins" \
  MUTATION_DIFF_RESULTS_DIR="$skip_results" \
  bash "$script_dir/mutation-diff.sh" "$head_sha"
assert_status stubbed_skip_unchanged 0 "$last_status"
assert_contains 'Skipping pkg/gitops/diff: no changes against' "$test_root/stdout"
assert_contains $'pkg/gitops/diff\tskipped\t' "$skip_results/manifest.tsv"
assert_not_contains 'gremlins ' "$MUTATION_TEST_GREMLINS_LOG"

run_cmd env PATH="$stub_bin:$PATH" \
  MUTATION_TEST_BASELINE_FAIL=1 \
  MUTATION_DIFF_REPO="$stub_repo" \
  MUTATION_DIFF_TARGETS=pkg/gitops/plan \
  MUTATION_DIFF_GREMLINS_BIN="$stub_bin/gremlins" \
  MUTATION_DIFF_RESULTS_DIR="$test_root/baseline-fail" \
  bash "$script_dir/mutation-diff.sh" "$base_sha"
assert_status baseline_failure 1 "$last_status"

run_cmd env PATH="$stub_bin:$PATH" \
  MUTATION_TEST_GREMLINS_FAIL=1 \
  MUTATION_DIFF_REPO="$stub_repo" \
  MUTATION_DIFF_TARGETS=pkg/gitops/plan \
  MUTATION_DIFF_GREMLINS_BIN="$stub_bin/gremlins" \
  MUTATION_DIFF_RESULTS_DIR="$test_root/gremlins-fail" \
  MUTATION_DIFF_SKIP_BASELINE=1 \
  bash "$script_dir/mutation-diff.sh" "$base_sha"
assert_status gremlins_failure 1 "$last_status"

run_cmd env PATH="$stub_bin:$PATH" \
  MUTATION_DIFF_REPO="$stub_repo" \
  MUTATION_DIFF_TARGETS=not-a-target \
  MUTATION_DIFF_GREMLINS_BIN="$stub_bin/gremlins" \
  MUTATION_DIFF_RESULTS_DIR="$test_root/bad-target" \
  MUTATION_DIFF_SKIP_BASELINE=1 \
  bash "$script_dir/mutation-diff.sh" "$base_sha"
assert_status mutation_diff_invalid_target 1 "$last_status"

stale_results="$test_root/stale-results"
mkdir -p "$stale_results"
write_report "$stale_results/plan.json" '{
  "go_module": "github.com/orang-gaboets/octostate",
  "files": [
    {
      "file_name": "plan.go",
      "mutations": [
        {"line": 22, "column": 4, "type": "CONDITIONALS_BOUNDARY", "status": "LIVED"}
      ]
    }
  ]
}'
run_cmd env PATH="$stub_bin:$PATH" \
  MUTATION_TEST_EMPTY_JSON=1 \
  MUTATION_DIFF_REPO="$stub_repo" \
  MUTATION_DIFF_TARGETS=pkg/gitops/plan \
  MUTATION_DIFF_GREMLINS_BIN="$stub_bin/gremlins" \
  MUTATION_DIFF_RESULTS_DIR="$stale_results" \
  MUTATION_DIFF_SKIP_BASELINE=1 \
  bash "$script_dir/mutation-diff.sh" "$base_sha"
assert_status stale_results_rejected 1 "$last_status"
assert_contains 'results directory must be empty' "$test_root/stderr"

# Token variables must not leak into the baseline or mutation children.
: >"$MUTATION_TEST_GO_LOG"
run_cmd env PATH="$stub_bin:$PATH" \
  OCTOSTATE_GITHUB_TOKEN=secret-token \
  GH_TOKEN=secret-token \
  GITHUB_TOKEN=secret-token \
  MUTATION_DIFF_REPO="$stub_repo" \
  MUTATION_DIFF_TARGETS=pkg/gitops/plan \
  MUTATION_DIFF_GREMLINS_BIN="$stub_bin/gremlins" \
  MUTATION_DIFF_RESULTS_DIR="$test_root/token-results" \
  bash "$script_dir/mutation-diff.sh" "$base_sha"
assert_status tokens_unset 0 "$last_status"
assert_not_contains 'secret-token' "$test_root/stdout"
assert_not_contains 'secret-token' "$test_root/stderr"
assert_contains 'OCTOSTATE_GITHUB_TOKEN=' "$MUTATION_TEST_GO_LOG"
assert_not_contains 'OCTOSTATE_GITHUB_TOKEN=secret-token' "$MUTATION_TEST_GO_LOG"
assert_not_contains 'GH_TOKEN=secret-token' "$MUTATION_TEST_GO_LOG"
assert_not_contains 'GITHUB_TOKEN=secret-token' "$MUTATION_TEST_GO_LOG"

# --- workflow contract ------------------------------------------------------

workflow="$repo_root/.github/workflows/mutation-testing.yml"
[ -f "$workflow" ] || fail 'mutation-testing workflow is missing'

python3 - "$workflow" <<'PY'
import pathlib, re, sys
text = pathlib.Path(sys.argv[1]).read_text()
if "workflow_dispatch:" not in text:
    raise SystemExit("workflow must be workflow_dispatch only")
for forbidden in ("pull_request:", "push:", "schedule:"):
    if re.search(rf"(?m)^  {re.escape(forbidden)}", text) or re.search(rf"(?m)^{re.escape(forbidden)}", text):
        raise SystemExit(f"workflow must not use {forbidden}")
required = [
    "permissions:\n  contents: read",
    "cancel-in-progress: false",
    "group: mutation-testing",
    "timeout-minutes: 20",
    "timeout 15m",
    "persist-credentials: false",
    "GOPROXY=off",
    "retention-days: 14",
    "ubuntu-latest",
    "cache: false",
    "mutation-isolate.sh",
]
for item in required:
    if item not in text:
        raise SystemExit(f"workflow missing required contract: {item}")
if "secrets." in text:
    raise SystemExit("workflow must not reference secrets")

in_run = False
run_indent = 0
for line in text.splitlines():
    if re.match(r"^(\s*)run:\s*\|?\s*$", line) or re.match(r"^(\s*)run:\s+\S", line):
        in_run = True
        run_indent = len(line) - len(line.lstrip(" "))
        if "${{" in line:
            raise SystemExit(f"workflow interpolates expressions inside run: {line}")
        continue
    if in_run:
        if line.strip() == "":
            continue
        indent = len(line) - len(line.lstrip(" "))
        if indent <= run_indent:
            in_run = False
        elif "${{" in line:
            raise SystemExit(f"workflow interpolates expressions inside run: {line}")
print("workflow contract checks passed")
PY

if ! sudo -n true >/dev/null 2>&1; then
  fail 'passwordless sudo is required for the isolation boundary check'
fi
run_cmd bash "$script_dir/mutation-isolate.sh" check-boundary
assert_status isolation_boundary 0 "$last_status"
assert_contains 'mutation isolation boundary check passed' "$test_root/stdout"

restore_repo="$test_root/restore-repo"
init_repo "$restore_repo"
restore_sha=$(commit_file "$restore_repo" plan.go 'package plan')
printf 'tampered\n' >"$restore_repo/plan.go"
run_cmd env MUTATION_ISOLATE_TESTED="$restore_repo" TESTED_SHA="$restore_sha" \
  bash "$script_dir/mutation-isolate.sh" restore-checkout
assert_status restore_checkout_after_baseline_tamper 0 "$last_status"
[ "$(git -C "$restore_repo" rev-parse HEAD)" = "$restore_sha" ] \
  || fail 'restore-checkout did not keep the pinned revision'
grep -Fx 'package plan' "$restore_repo/plan.go" >/dev/null \
  || fail 'restore-checkout did not revert baseline checkout changes'

echo "mutation-testing tests passed"
