#!/usr/bin/env ruby

require "yaml"

ROOT = File.expand_path("../..", __dir__)
WORKFLOW_PATH = ENV.fetch(
  "GO_TOOLCHAIN_CANDIDATE_WORKFLOW",
  File.join(ROOT, ".github/workflows/go-toolchain-remediation.yml")
)
FIXTURE_PATH = ENV.fetch(
  "GO_TOOLCHAIN_CANDIDATE_FIXTURE",
  File.join(ROOT, ".github/scripts/testdata/go-toolchain-candidate/go.mod")
)

CLASSIFIED_TARGET = "${{ steps.classification.outputs.target_version }}"
CANDIDATE_GATE = "steps.existing-work.outputs.proceed == 'true'"
GUARD_MESSAGE = 'echo "Candidate validation is using $actual_go_version instead of $TARGET_VERSION." >&2'

def require_check(condition, message)
  abort "FAIL: #{message}" unless condition
end

def parse_go_version_file(contents, gotoolchain)
  unless gotoolchain == "local"
    toolchain = contents.match(/^toolchain go(1\.\d+(?:\.\d+|(?:beta|rc)\d+)?)/)
    return toolchain[1] if toolchain
  end

  language = contents.match(/^go (\d+(?:\.\d+)*(?:\.\d+|(?:beta|rc)\d+)?)/)
  language ? language[1] : ""
end

def go_native_version?(version)
  /^go[1-9]\d*\.(0|[1-9]\d*)(?:\.(0|[1-9]\d*)|(?:beta|rc)[1-9]\d*)?$/.match?(version)
end

def step_named(steps, name)
  found = steps.find { |step| step.is_a?(Hash) && step["name"] == name }
  require_check(found, "missing workflow step #{name}")
  found
end

workflow_text = File.read(WORKFLOW_PATH)
fixture_text = File.read(FIXTURE_PATH)

require_check(fixture_text.include?("go 1.26.11\n"), "fixture must keep the lower go directive from run 48879133961")
require_check(fixture_text.include?("toolchain go1.26.12\n"), "fixture must keep the newer toolchain directive from run 48879133961")
require_check(
  parse_go_version_file(fixture_text, "local") == "1.26.11",
  "pinned setup-go parser under GOTOOLCHAIN=local must select the go directive for the fixture"
)
require_check(
  parse_go_version_file(fixture_text, nil) == "1.26.12",
  "pinned setup-go parser must select the toolchain directive when GOTOOLCHAIN is unset"
)
require_check(
  go_native_version?("go1.26.12"),
  "classified target go1.26.12 must match the pinned setup-go native version syntax"
)

require_check(!workflow_text.include?("GOTOOLCHAIN"), "workflow must keep the setup-go GOTOOLCHAIN=local export and must not override it")

workflow = YAML.safe_load(workflow_text)
steps = workflow.fetch("jobs").fetch("remediate").fetch("steps")
initial = step_named(steps, "Set up Go")
candidate = step_named(steps, "Set up candidate Go")
validate = step_named(steps, "Build and validate candidate")

require_check(initial.fetch("uses") == candidate.fetch("uses"), "candidate setup-go pin must match the initial setup step")
require_check(
  initial.fetch("with") == { "go-version-file" => "go.mod", "cache" => true },
  "initial setup-go inputs changed"
)
require_check(candidate.fetch("if") == CANDIDATE_GATE, "candidate setup gate changed")
require_check(!candidate.key?("continue-on-error"), "candidate setup must fail closed")
require_check(
  candidate.fetch("with") == { "go-version" => CLASSIFIED_TARGET, "cache" => true },
  "candidate setup must install the classified target with caching enabled"
)

require_check(validate.fetch("if") == CANDIDATE_GATE, "candidate validation gate changed")
require_check(validate.dig("env", "TARGET_VERSION") == CLASSIFIED_TARGET, "candidate validation target changed")
require_check(!validate.key?("continue-on-error"), "candidate validation must fail closed")

run = validate.fetch("run")
guard_at = run.index(GUARD_MESSAGE)
test_at = run.index("go test ./...")
vet_at = run.index("go vet ./...")
scan_at = run.index("go run golang.org/x/vuln/cmd/govulncheck@v1.5.0 -json ./...")
verify_at = run.index("go run ./cmd/go-toolchain-remediation verify")
require_check(guard_at, "candidate validation is missing the exact-version guard")
require_check(test_at && guard_at < test_at, "exact-version guard must run before candidate tests")
require_check(vet_at && test_at < vet_at, "candidate vet must follow tests")
require_check(scan_at && vet_at < scan_at, "candidate scan must follow vet")
require_check(verify_at && scan_at < verify_at, "candidate verification must follow the scan")

puts "go toolchain candidate setup checks passed"
