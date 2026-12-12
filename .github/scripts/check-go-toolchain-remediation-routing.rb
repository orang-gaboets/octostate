#!/usr/bin/env ruby

require "yaml"
require "open3"
require "tmpdir"

workflow_path = ".github/workflows/go-toolchain-remediation.yml"
workflow = YAML.safe_load(File.read(workflow_path))
triggers = workflow["on"] || workflow[true]
jobs = workflow.fetch("jobs")
remediate = jobs.fetch("remediate")

def require_check(condition, message)
  abort "FAIL: #{message}" unless condition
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
setup_index = steps.index { |step| step["name"] == "Set up candidate Go" }
validation_index = steps.index { |step| step["name"] == "Build and validate candidate" }
require_check(setup_index && validation_index && setup_index < validation_index, "candidate setup must precede validation")

setup = steps.fetch(setup_index)
require_check(setup.fetch("if") == "steps.existing-work.outputs.proceed == 'true'", "candidate setup must follow duplicate checks")
initial_setup = steps.find { |step| step["name"] == "Set up Go" }
require_check(initial_setup && setup.fetch("uses") == initial_setup.fetch("uses") && setup.fetch("uses").match?(/\Aactions\/setup-go@[0-9a-f]{40}\z/), "both setup steps must use the same pinned action")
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
require_check(validation.fetch("env").fetch("TARGET_VERSION") == '${{ steps.classification.outputs.target_version }}', "candidate validation must use the classified target")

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

puts "go toolchain remediation workflow routing checks passed"
