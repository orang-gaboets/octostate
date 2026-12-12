#!/usr/bin/env bash
set -euo pipefail

repo_root=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/../.." && pwd)
fixture="${repo_root}/.github/scripts/testdata/go-toolchain-candidate/go.mod"
workflow="${repo_root}/.github/workflows/go-toolchain-remediation.yml"

go_directive=$(awk '/^go / { print $2; exit }' "$fixture")
toolchain=$(awk '/^toolchain / { print $2; exit }' "$fixture")
if [ "$go_directive" != "1.26.11" ] || [ "$toolchain" != "go1.26.12" ]; then
  echo "fixture must represent go 1.26.11 plus toolchain go1.26.12" >&2
  exit 1
fi

run_script=$(ruby -ryaml -e '
  workflow = YAML.safe_load(File.read(ARGV[0]))
  steps = workflow.fetch("jobs").fetch("remediate").fetch("steps")
  step = steps.find { |item| item["name"] == "Build and validate candidate" }
  abort "missing candidate validation step" if step.nil?
  print step.fetch("run")
' "$workflow")

test_root=$(mktemp -d)
trap 'rm -rf "$test_root"' EXIT

make_stub() {
  local stub_dir="$1"
  mkdir -p "$stub_dir"
  cat >"${stub_dir}/go" <<'EOF'
#!/bin/sh
set -eu
if [ "${GOTOOLCHAIN:-}" != "local" ]; then
  echo "candidate go saw GOTOOLCHAIN=${GOTOOLCHAIN:-<unset>}" >&2
  exit 97
fi
printf '%s\n' "$*" >>"${GO_STUB_LOG:?}"
if [ "$1" = "env" ] && [ "$2" = "GOVERSION" ]; then
  printf '%s\n' "${GO_STUB_VERSION:?}"
fi
exit 0
EOF
  chmod +x "${stub_dir}/go"
}

run_candidate() {
  local name="$1"
  local stub_version="$2"
  local expected_status="$3"
  local case_dir="${test_root}/${name}"
  local log="${case_dir}/go.log"
  mkdir -p "$case_dir"
  : >"$log"
  make_stub "${case_dir}/bin"

  set +e
  (
    cd "$case_dir"
    GOTOOLCHAIN=local \
      TARGET_VERSION="$toolchain" \
      RUNNER_TEMP="${case_dir}/runner" \
      GO_STUB_LOG="$log" \
      GO_STUB_VERSION="$stub_version" \
      PATH="${case_dir}/bin:${PATH}" \
      bash -c "$run_script"
  ) >"${case_dir}/stdout" 2>"${case_dir}/stderr"
  actual_status=$?
  set -e

  if [ "$actual_status" -ne "$expected_status" ]; then
    echo "case ${name}: expected status ${expected_status}, got ${actual_status}" >&2
    cat "${case_dir}/stderr" >&2 || true
    exit 1
  fi
}

run_candidate "mismatch" "go${go_directive}" 1
mismatch_stderr=$(cat "${test_root}/mismatch/stderr")
expected_stderr=$(printf 'Candidate validation is using go%s instead of %s.\n' "$go_directive" "$toolchain")
if [ "$mismatch_stderr" != "$expected_stderr" ]; then
  echo "case mismatch: unexpected stderr" >&2
  printf '%s' "$mismatch_stderr" >&2
  exit 1
fi
if [ "$(cat "${test_root}/mismatch/go.log")" != "env GOVERSION" ]; then
  echo "case mismatch: candidate commands ran after the version guard" >&2
  cat "${test_root}/mismatch/go.log" >&2
  exit 1
fi
if [ -e "${test_root}/mismatch/runner/go-toolchain-remediation/post-update-govulncheck.json" ]; then
  echo "case mismatch: post-update scan ran after the version guard" >&2
  exit 1
fi

run_candidate "match" "$toolchain" 0
if [ -s "${test_root}/match/stderr" ]; then
  echo "case match: expected empty stderr" >&2
  cat "${test_root}/match/stderr" >&2
  exit 1
fi
expected_log=$(cat <<'EOF'
env GOVERSION
test ./...
vet ./...
run golang.org/x/vuln/cmd/govulncheck@v1.5.0 -json ./...
run ./cmd/go-toolchain-remediation verify
EOF
)
actual_prefixes=$(awk '{
  if ($1 == "env") print
  else if ($1 == "test" || $1 == "vet") print $1, $2
  else if ($1 == "run" && $2 ~ /^golang.org/) print $1, $2, $3, $4
  else if ($1 == "run") print $1, $2, $3
}' "${test_root}/match/go.log")
if [ "$actual_prefixes" != "$expected_log" ]; then
  echo "case match: candidate commands did not follow the version guard" >&2
  cat "${test_root}/match/go.log" >&2
  exit 1
fi
if [ ! -f "${test_root}/match/runner/go-toolchain-remediation/post-update-govulncheck.json" ]; then
  echo "case match: post-update scan did not run after the version guard" >&2
  exit 1
fi

echo "go toolchain candidate guard checks passed"
