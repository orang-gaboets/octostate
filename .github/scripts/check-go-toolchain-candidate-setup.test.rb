#!/usr/bin/env ruby

require "open3"
require "tempfile"

ROOT = File.expand_path("../..", __dir__)
CHECKER = File.join(ROOT, ".github/scripts/check-go-toolchain-candidate-setup.rb")
WORKFLOW = File.join(ROOT, ".github/workflows/go-toolchain-remediation.yml")
FIXTURE = File.join(ROOT, ".github/scripts/testdata/go-toolchain-candidate/go.mod")

def run_checker(env)
  stdout, stderr, status = Open3.capture3(env, "ruby", CHECKER, chdir: ROOT)
  [stdout, stderr, status]
end

stdout, stderr, status = run_checker({})
abort "checker rejected the current workflow:\n#{stderr}" unless status.success?
abort "checker produced unexpected stdout:\n#{stdout}" unless stdout.include?("go toolchain candidate setup checks passed")

workflow = File.read(WORKFLOW)
mutations = {
  "candidate go-version-file" => workflow.sub(
    "go-version: ${{ steps.classification.outputs.target_version }}\n",
    "go-version-file: go.mod\n"
  ),
  "candidate cache disabled" => workflow.sub(
    "          go-version: ${{ steps.classification.outputs.target_version }}\n          cache: true\n",
    "          go-version: ${{ steps.classification.outputs.target_version }}\n"
  ),
  "GOTOOLCHAIN override" => workflow.sub("env:\n", "env:\n  GOTOOLCHAIN: auto\n"),
  "version guard removed" => workflow.sub(
    "            echo \"Candidate validation is using $actual_go_version instead of $TARGET_VERSION.\" >&2\n",
    ""
  ),
  "tests before version guard" => workflow.sub(
    "actual_go_version=\"$(go env GOVERSION)\"",
    "go test ./...\n          actual_go_version=\"$(go env GOVERSION)\""
  )
}

mutations.each do |name, changed|
  abort "could not prepare #{name}" if changed == workflow
  Tempfile.create(["go-toolchain-candidate", ".yml"]) do |file|
    file.write(changed)
    file.flush
    _stdout, mutation_stderr, mutation_status = run_checker(
      "GO_TOOLCHAIN_CANDIDATE_WORKFLOW" => file.path
    )
    abort "checker accepted #{name}" if mutation_status.success?
    abort "checker did not report #{name}: #{mutation_stderr}" unless mutation_stderr.include?("FAIL:")
  end
end

fixture = File.read(FIXTURE)
broken_fixture = fixture.sub("toolchain go1.26.12\n", "")
abort "could not prepare fixture mutation" if broken_fixture == fixture
Tempfile.create(["go-toolchain-candidate", ".mod"]) do |file|
  file.write(broken_fixture)
  file.flush
  _stdout, fixture_stderr, fixture_status = run_checker(
    "GO_TOOLCHAIN_CANDIDATE_FIXTURE" => file.path
  )
  abort "checker accepted a fixture without the newer toolchain directive" if fixture_status.success?
  abort "checker did not report the fixture mutation: #{fixture_stderr}" unless fixture_stderr.include?("FAIL:")
end

puts "go toolchain candidate setup checker tests passed"
