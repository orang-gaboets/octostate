#!/usr/bin/env ruby

require "yaml"
require "open3"
require "tmpdir"

fixture_mode = ENV.key?("GO_TOOLCHAIN_REMEDIATION_WORKFLOW_PATH")
workflow_path = ENV.fetch("GO_TOOLCHAIN_REMEDIATION_WORKFLOW_PATH", ".github/workflows/go-toolchain-remediation.yml")
workflow = YAML.safe_load(File.read(workflow_path))
triggers = workflow["on"] || workflow[true]
jobs = workflow.fetch("jobs")
remediate = jobs.fetch("remediate")

def require_check(condition, message)
  abort "FAIL: #{message}" unless condition
end

def require_fail_closed(node, message)
  require_check(!node.key?("continue-on-error") || node["continue-on-error"] == false, message)
end

def require_local_toolchain(node, scope)
  env = node.fetch("env", {})
  require_check(env.is_a?(Hash), "#{scope} environment must be a mapping")
  require_check(!env.key?("GOTOOLCHAIN") || env["GOTOOLCHAIN"] == "local", "#{scope} GOTOOLCHAIN must be local")
end

require_check(triggers.keys.sort == %w[schedule workflow_dispatch], "workflow triggers changed")
require_check(triggers.fetch("workflow_dispatch") == {}, "manual dispatch must not expose temporary authentication inputs")
require_check(jobs.keys == ["remediate"], "only the normal remediation job should remain")
require_check(
  remediate.fetch("if") == "github.ref == 'refs/heads/main'",
  "remediation must remain restricted to main for scheduled and manual runs"
)
require_check(workflow.fetch("permissions") == { "contents" => "read" }, "workflow must retain read-only default permissions")

concurrency = remediate.fetch("concurrency")
require_check(concurrency.fetch("group") == 'go-toolchain-remediation-${{ github.repository }}', "remediation runs must serialize per repository")
require_check(concurrency.fetch("cancel-in-progress") == false, "running remediation jobs must not be cancelled")

environment = remediate.fetch("environment")
require_check(environment.fetch("name") == "go-toolchain-remediation", "remediation must retain its protected environment")
require_check(environment.fetch("deployment") == false, "remediation environment must not create deployment records")

steps = remediate.fetch("steps")
require_fail_closed(remediate, "remediation job must fail closed")
require_local_toolchain(workflow, "workflow")
require_local_toolchain(remediate, "job")
steps.each do |step|
  require_local_toolchain(step, "step")
  run = step["run"]
  next unless run.is_a?(String)

  override = /
    \bGOTOOLCHAIN\s*(?:=|<<) |
    \b(?:export|unset)\b[^\n;&|]*\bGOTOOLCHAIN\b |
    \benv\b[^\n;&|]*(?:-u\s*|--unset(?:=|\s+))["']?GOTOOLCHAIN\b |
    \bgo\s+env\s+-(?:w|u)\b[^\n]*\bGOTOOLCHAIN\b |
    \bGOTOOLCHAIN\b[^\n]*\bGITHUB_ENV\b |
    \bGITHUB_ENV\b[^\n]*\bGOTOOLCHAIN\b
  /x
  require_check(!run.match?(override), "run steps must not change GOTOOLCHAIN")
end
setup_index = steps.index { |step| step["name"] == "Set up candidate Go" }
validation_index = steps.index { |step| step["name"] == "Build and validate candidate" }
require_check(setup_index && validation_index && setup_index < validation_index, "candidate setup must precede validation")

setup = steps.fetch(setup_index)
require_check(setup.fetch("if") == "steps.existing-work.outputs.proceed == 'true'", "candidate setup must follow duplicate checks")
require_fail_closed(setup, "candidate setup must fail closed")
initial_index = steps.index { |step| step["name"] == "Set up Go" }
require_check(initial_index && initial_index < setup_index, "initial Go setup must precede candidate setup")
initial_setup = steps.fetch(initial_index)
require_check(initial_setup && initial_setup["uses"].is_a?(String) && initial_setup["uses"].match?(/\Aactions\/setup-go@[0-9a-f]{40}\z/), "initial Go setup must use pinned actions/setup-go")
require_check(initial_setup["with"] == { "go-version-file" => "go.mod", "cache" => true }, "initial Go setup must use go.mod and caching")
require_check(setup["uses"] == initial_setup["uses"], "initial and candidate setup-go pins must match")
require_check(setup.fetch("with") == {
  "go-version" => '${{ steps.classification.outputs.target_version }}',
  "cache" => true
}, "candidate setup must use the classified target and cache")

ci_workflow = YAML.safe_load(File.read(".github/workflows/ci.yml"))
ci_steps = ci_workflow.fetch("jobs").fetch("shell-harnesses").fetch("steps")
ci_baseline = ci_steps.find { |step| step["name"] == "Set up Go remediation fixture baseline" }
ci_setup = ci_steps.find { |step| step["name"] == "Set up Go remediation candidate fixture" }
require_check(ci_baseline && ci_baseline.fetch("uses") == setup.fetch("uses"), "fixture baseline must exercise the same pinned setup-go action")
require_check(ci_setup && ci_setup.fetch("uses") == setup.fetch("uses"), "candidate fixture must exercise the same pinned setup-go action")
require_check(ci_setup.fetch("with") == { "go-version" => "go1.26.12", "cache" => false }, "candidate fixture must use the explicit target")
require_check(ci_setup.fetch("env").fetch("GOTOOLCHAIN") == "local", "candidate fixture setup must disable toolchain switching")

validation = steps.fetch(validation_index)
require_check(validation.fetch("if") == setup.fetch("if"), "candidate validation must follow duplicate checks")
require_fail_closed(validation, "candidate validation must fail closed")
require_check(validation.fetch("env").fetch("TARGET_VERSION") == '${{ steps.classification.outputs.target_version }}', "candidate validation must use the classified target")

# Never execute a workflow supplied for structural mutation checks.
unless fixture_mode
  Dir.mktmpdir("go-remediation-routing-") do |dir|
    go_stub = File.join(dir, "go")
    File.write(go_stub, <<~'SH')
      #!/bin/sh
      printf '%s\n' "$*" >> "$GO_CALL_LOG"
      if [ "$1" = env ] && [ "$2" = GOVERSION ]; then
        printf '%s\n' "$FAKE_GO_VERSION"
      fi
    SH
    File.chmod(0o755, go_stub)

    ["go1.26.11", "go1.26.12"].each do |version|
      log = File.join(dir, "calls-#{version}")
      env = {
        "PATH" => "#{dir}:#{ENV.fetch('PATH')}",
        "RUNNER_TEMP" => dir,
        "TARGET_VERSION" => "go1.26.12",
        "GOTOOLCHAIN" => "local",
        "GO_CALL_LOG" => log,
        "FAKE_GO_VERSION" => version
      }
      _, stderr, status = Open3.capture3(env, "bash", "--noprofile", "--norc", "-e", "-o", "pipefail", "-c", validation.fetch("run"))
      calls = File.readlines(log, chomp: true)

      if version == "go1.26.11"
        require_check(!status.success? && calls == ["env GOVERSION"], "mismatched candidate must stop before validation")
        require_check(stderr.include?("Candidate validation is using go1.26.11 instead of go1.26.12."), "mismatch diagnostic must identify both versions")
      else
        expected = ["env GOVERSION", "test ./...", "vet ./...", "run golang.org/x/vuln/cmd/govulncheck@v1.5.0 -json ./..."]
        require_check(status.success? && calls[0, 4] == expected && calls.length == 5, "matching candidate must run tests, vet, scan, and verification in order")
        require_check(calls[4].start_with?("run ./cmd/go-toolchain-remediation verify ") && calls[4].end_with?(" --target go1.26.12"), "matching candidate must verify the classified target last")
      end
    end
  end
end

puts fixture_mode ? "go toolchain remediation workflow structural checks passed" : "go toolchain remediation workflow routing checks passed"
