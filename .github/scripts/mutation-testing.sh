#!/usr/bin/env bash
set -euo pipefail

# Hosted mutation-testing helpers: input validation, trusted-history checks,
# provenance recording, and result classification. The workflow passes every
# dispatch input through the environment.

readonly SHA_PATTERN='^[0-9a-f]{40}$'
readonly ALLOWED_TARGETS=(
  pkg/gitops/plan
  pkg/gitops/diff
  pkg/gitops/apply
  internal/teamorigin
  all-four
)
readonly EMPTY_RUN_NOTICE='empty run, no mutation-testing evidence'
SCRIPT_DIR=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
readonly SCRIPT_DIR
readonly DEFAULT_REVIEWED_SHAS_FILE="$SCRIPT_DIR/../mutation-testing-reviewed-shas.txt"
readonly ALL_PACKAGES=(
  pkg/gitops/plan
  pkg/gitops/diff
  pkg/gitops/apply
  internal/teamorigin
)

usage() {
  echo "usage: $0 validate-inputs|verify-revisions|write-provenance|classify|record-incomplete" >&2
  exit 2
}

die() {
  echo "mutation-testing: $*" >&2
  exit 1
}

write_output() {
  local key=$1
  local value=$2
  if [ -n "${GITHUB_OUTPUT:-}" ]; then
    printf '%s=%s\n' "$key" "$value" >>"$GITHUB_OUTPUT"
  fi
}

append_summary() {
  local text=$1
  if [ -n "${GITHUB_STEP_SUMMARY:-}" ]; then
    printf '%s\n' "$text" >>"$GITHUB_STEP_SUMMARY"
  fi
  printf '%s\n' "$text"
}

is_full_sha() {
  [[ ${1:-} =~ $SHA_PATTERN ]]
}

is_allowed_target() {
  local candidate=$1
  local allowed
  for allowed in "${ALLOWED_TARGETS[@]}"; do
    if [ "$candidate" = "$allowed" ]; then
      return 0
    fi
  done
  return 1
}

require_env() {
  local name=$1
  if [ -z "${!name:-}" ]; then
    die "$name is required"
  fi
}

validate_inputs() {
  require_env TESTED_SHA
  require_env BASE_SHA
  require_env TARGETS

  is_full_sha "$TESTED_SHA" || die 'tested_sha must be a full 40-character lowercase hex commit SHA'
  is_full_sha "$BASE_SHA" || die 'base_sha must be a full 40-character lowercase hex commit SHA'
  is_allowed_target "$TARGETS" || die "targets must be one of: ${ALLOWED_TARGETS[*]}"

  write_output tested_sha "$TESTED_SHA"
  write_output base_sha "$BASE_SHA"
  write_output targets "$TARGETS"
}

fetch_trusted_refs() {
  if [ "${MUTATION_TESTING_FETCH:-1}" != 1 ]; then
    return
  fi

  git fetch --no-tags --prune origin '+refs/heads/main:refs/remotes/origin/main'
}

reviewed_shas_file() {
  if [ -n "${MUTATION_TESTING_REVIEWED_SHAS_FILE:-}" ]; then
    printf '%s\n' "$MUTATION_TESTING_REVIEWED_SHAS_FILE"
    return
  fi
  printf '%s\n' "$DEFAULT_REVIEWED_SHAS_FILE"
}

is_reviewed_historical_sha() {
  local sha=$1
  local file line
  file=$(reviewed_shas_file)
  [ -f "$file" ] || die "reviewed SHA allowlist is missing: $file"

  while IFS= read -r line || [ -n "$line" ]; do
    case "$line" in
      ''|\#*)
        continue
        ;;
    esac
    is_full_sha "$line" || die "reviewed SHA allowlist contains an invalid entry: $line"
    if [ "$line" = "$sha" ]; then
      return 0
    fi
  done <"$file"
  return 1
}

ensure_commit_object() {
  local sha=$1
  local label=$2

  if git cat-file -e "${sha}^{commit}" 2>/dev/null; then
    return
  fi

  if [ "${MUTATION_TESTING_FETCH:-1}" != 1 ]; then
    die "$label commit is not present: $sha"
  fi

  if ! git fetch --no-tags origin "$sha"; then
    die "failed to fetch $label commit $sha"
  fi
  git cat-file -e "${sha}^{commit}" 2>/dev/null || die "$label commit is not reachable after fetch: $sha"
}

is_on_trusted_history() {
  local sha=$1

  if git rev-parse --verify --quiet refs/remotes/origin/main >/dev/null; then
    if git merge-base --is-ancestor "$sha" refs/remotes/origin/main; then
      return 0
    fi
  fi

  if is_reviewed_historical_sha "$sha"; then
    return 0
  fi

  return 1
}

verify_one_revision() {
  local sha=$1
  local label=$2
  local resolved

  ensure_commit_object "$sha" "$label"
  resolved=$(git rev-parse --verify "${sha}^{commit}")
  [ "$resolved" = "$sha" ] || die "$label SHA did not resolve to the requested commit"

  if ! is_on_trusted_history "$sha"; then
    die "$label commit is not on trusted repository history: $sha"
  fi
}

verify_revisions() {
  validate_inputs
  fetch_trusted_refs
  verify_one_revision "$TESTED_SHA" tested
  verify_one_revision "$BASE_SHA" base
}

write_provenance() {
  require_env WORKFLOW_SHA
  require_env TESTED_SHA
  require_env BASE_SHA
  require_env TARGETS
  require_env GREMLINS_VERSION
  require_env GO_VERSION

  append_summary '## Mutation-testing provenance'
  append_summary ''
  append_summary "| Field | Value |"
  append_summary "| --- | --- |"
  append_summary "| Workflow SHA | \`$WORKFLOW_SHA\` |"
  append_summary "| Tested SHA | \`$TESTED_SHA\` |"
  append_summary "| Base SHA | \`$BASE_SHA\` |"
  append_summary "| Targets | \`$TARGETS\` |"
  append_summary "| Gremlins | \`$GREMLINS_VERSION\` |"
  append_summary "| Go | \`$GO_VERSION\` |"
  append_summary ''
}

json_is_gremlins_report() {
  local file=$1
  jq -e '
    type == "object" and
    (.files | type) == "array" and
    all(.files[]?;
      type == "object" and
      (.file_name | type) == "string" and
      (.mutations | type) == "array" and
      all(.mutations[]?;
        type == "object" and
        (.status | IN("KILLED", "LIVED", "NOT VIABLE", "TIMED OUT", "NOT COVERED", "SKIPPED")) and
        (.type | type) == "string" and
        (.line | type) == "number"
      )
    )
  ' "$file" >/dev/null
}

sanitize_annotation_path() {
  local package=$1
  local file_name=$2
  local combined

  case "$file_name" in
    *$'\n'*|*$'\r'*|*..*)
      die "refusing unsafe mutation path: $file_name"
      ;;
  esac

  if [[ "$file_name" = /* ]]; then
    combined=$file_name
  elif [[ "$file_name" = "$package"/* ]]; then
    combined=$file_name
  else
    combined="$package/$file_name"
  fi

  combined=${combined#"$PWD"/}
  printf '%s\n' "$combined"
}

count_status() {
  local file=$1
  local status=$2
  jq -r --arg status "$status" '
    [.files[]?.mutations[]? | select(.status == $status)] | length
  ' "$file"
}

classify_package_json() {
  local package=$1
  local json_file=$2
  local killed lived not_viable timed_out not_covered skipped selected

  [ -f "$json_file" ] || die "missing Gremlins JSON for $package"
  json_is_gremlins_report "$json_file" || die "malformed Gremlins JSON for $package"

  killed=$(count_status "$json_file" KILLED)
  lived=$(count_status "$json_file" LIVED)
  not_viable=$(count_status "$json_file" 'NOT VIABLE')
  timed_out=$(count_status "$json_file" 'TIMED OUT')
  not_covered=$(count_status "$json_file" 'NOT COVERED')
  skipped=$(count_status "$json_file" SKIPPED)
  selected=$((killed + lived + not_viable + timed_out + not_covered))

  printf '%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n' \
    "$package" "$selected" "$killed" "$lived" "$not_viable" "$timed_out" "$not_covered" "$skipped"
}

emit_lived_annotations() {
  local package=$1
  local json_file=$2
  local file_name line mutation_type path

  while IFS=$'\t' read -r file_name line mutation_type; do
    [ -n "$file_name" ] || continue
    path=$(sanitize_annotation_path "$package" "$file_name")
    printf '::warning file=%s,line=%s,title=Lived mutant::%s lived at %s:%s; Gremlins process-level LIVED is triage input, not a gate\n' \
      "$path" "$line" "$mutation_type" "$path" "$line"
  done < <(
    jq -r '
      .files[]? as $file
      | $file.mutations[]?
      | select(.status == "LIVED")
      | [$file.file_name, (.line | tostring), .type]
      | @tsv
    ' "$json_file"
  )
}

expected_packages() {
  require_env TARGETS
  is_allowed_target "$TARGETS" || die "targets must be one of: ${ALLOWED_TARGETS[*]}"
  case "$TARGETS" in
    all-four)
      printf '%s\n' "${ALL_PACKAGES[@]}"
      ;;
    *)
      printf '%s\n' "$TARGETS"
      ;;
  esac
}

expected_json_name() {
  local package=$1
  printf '%s.json\n' "${package##*/}"
}

validate_manifest() {
  local manifest=$1
  local results_dir=$2
  local package status json_name extra
  local expected
  local -A seen=()
  local row_count=0

  [ -s "$manifest" ] || die 'results manifest is empty'

  while IFS=$'\t' read -r package status json_name extra || [ -n "${package:-}" ]; do
    [ -n "$package" ] || die 'manifest contains an empty package row'
    [ -z "${extra:-}" ] || die "manifest row for $package has unexpected extra fields"
    if [ -n "${seen[$package]:-}" ]; then
      die "manifest contains duplicate package: $package"
    fi
    seen[$package]=1
    row_count=$((row_count + 1))

    case "$status" in
      skipped|empty)
        [ -z "${json_name:-}" ] || die "manifest row for $package is inconsistent: $status must not name a report"
        if [ -e "$results_dir/$(expected_json_name "$package")" ]; then
          die "manifest row for $package is inconsistent: report exists for $status"
        fi
        ;;
      ran)
        [ "$json_name" = "$(expected_json_name "$package")" ] \
          || die "manifest row for $package is inconsistent: expected report $(expected_json_name "$package")"
        [ -f "$results_dir/$json_name" ] || die "missing Gremlins JSON for $package"
        ;;
      *)
        die "unknown manifest status for $package: $status"
        ;;
    esac
  done <"$manifest"

  [ "$row_count" -gt 0 ] || die 'results manifest is empty'

  while IFS= read -r expected; do
    [ -n "${seen[$expected]:-}" ] || die "manifest is missing requested package: $expected"
    unset "seen[$expected]"
  done < <(expected_packages)

  if [ "${#seen[@]}" -ne 0 ]; then
    die "manifest contains unexpected package: ${!seen[*]}"
  fi
}

classify() {
  local results_dir=${MUTATION_TESTING_RESULTS_DIR:-}
  local manifest
  local package status json_name json_file
  local selected killed lived not_viable timed_out not_covered
  local total_selected=0
  local total_killed=0
  local total_lived=0
  local total_not_viable=0
  local total_timed_out=0
  local total_not_covered=0
  local counts

  [ -n "$results_dir" ] || die 'MUTATION_TESTING_RESULTS_DIR is required'
  [ -d "$results_dir" ] || die "results directory is missing: $results_dir"
  command -v jq >/dev/null 2>&1 || die 'jq is required'

  manifest="$results_dir/manifest.tsv"
  [ -f "$manifest" ] || die 'results manifest is missing'
  validate_manifest "$manifest" "$results_dir"

  append_summary '## Mutation-testing results'
  append_summary ''
  append_summary 'Gremlins process-level KILLED means the mutated test process exited 1. That is not automatically a verified assertion failure; compilation or harness failures can produce the same status. Reproduce safety-relevant mutants and observe the expected assertion before counting a detection.'
  append_summary ''
  append_summary '| Package | Selected | Process-level KILLED | Lived | Not viable | Timed out | Not covered |'
  append_summary '| --- | ---: | ---: | ---: | ---: | ---: | ---: |'

  while IFS=$'\t' read -r package status json_name || [ -n "${package:-}" ]; do
    [ -n "$package" ] || continue
    case "$status" in
      skipped|empty)
        append_summary "| \`$package\` | 0 | 0 | 0 | 0 | 0 | 0 |"
        ;;
      ran)
        json_file="$results_dir/$json_name"
        counts=$(classify_package_json "$package" "$json_file")
        IFS=$'\t' read -r _ selected killed lived not_viable timed_out not_covered _ <<<"$counts"
        append_summary "| \`$package\` | $selected | $killed | $lived | $not_viable | $timed_out | $not_covered |"
        total_selected=$((total_selected + selected))
        total_killed=$((total_killed + killed))
        total_lived=$((total_lived + lived))
        total_not_viable=$((total_not_viable + not_viable))
        total_timed_out=$((total_timed_out + timed_out))
        total_not_covered=$((total_not_covered + not_covered))
        emit_lived_annotations "$package" "$json_file"
        ;;
      *)
        die "unknown manifest status for $package: $status"
        ;;
    esac
  done <"$manifest"

  append_summary ''
  append_summary "| Total | $total_selected | $total_killed | $total_lived | $total_not_viable | $total_timed_out | $total_not_covered |"
  append_summary ''

  if [ "$total_selected" -eq 0 ]; then
    printf '::notice::%s\n' "$EMPTY_RUN_NOTICE"
    append_summary "$EMPTY_RUN_NOTICE"
    write_output classification empty
    write_output selected 0
    return 0
  fi

  append_summary "Non-empty mutation run: $total_selected selected, $total_lived lived, $total_killed process-level KILLED."
  write_output classification nonempty
  write_output selected "$total_selected"
}

record_incomplete() {
  local reason=${1:-incomplete}
  append_summary '## Mutation-testing incomplete'
  append_summary ''
  append_summary "The run did not produce mutation-testing evidence: $reason."
  printf '::error::mutation testing incomplete: %s\n' "$reason"
  write_output classification incomplete
  exit 1
}

main() {
  local command=${1:-}
  case "$command" in
    validate-inputs)
      validate_inputs
      ;;
    verify-revisions)
      verify_revisions
      ;;
    write-provenance)
      write_provenance
      ;;
    classify)
      classify
      ;;
    record-incomplete)
      shift
      record_incomplete "${1:-incomplete}"
      ;;
    *)
      usage
      ;;
  esac
}

main "$@"
