#!/usr/bin/env ruby

require "open3"
require "tempfile"

ROOT = File.expand_path("../..", __dir__)
CHECKER = File.join(ROOT, ".github/scripts/check-go-toolchain-remediation-routing.rb")
WORKFLOW = File.join(ROOT, ".github/workflows/go-toolchain-remediation.yml")

def replace_once(text, before, after)
  abort "mutation anchor must occur exactly once: #{before.inspect}" unless text.scan(before).length == 1
  text.sub(before, after)
end

def run_checker(path = nil)
  env = { "GO_TOOLCHAIN_REMEDIATION_WORKFLOW_PATH" => path }
  Open3.capture3(env, "ruby", CHECKER, chdir: ROOT)
end

def check_fixture(text, diagnostic = nil)
  Tempfile.create(["remediation-workflow", ".yml"]) do |file|
    file.write(text)
    file.flush
    _stdout, stderr, status = run_checker(file.path)
    if diagnostic
      abort "mutation should fail with #{diagnostic.inspect}: #{stderr}" if status.success? || !stderr.lines.map(&:chomp).include?("FAIL: #{diagnostic}")
    else
      abort "valid fixture rejected: #{stderr}" unless status.success?
    end
  end
end

workflow = File.read(WORKFLOW)
_stdout, stderr, status = run_checker
abort "current workflow rejected: #{stderr}" unless status.success?

job = "    name: Propose Go toolchain remediation\n"
setup = "      - name: Set up candidate Go\n"
validate = "      - name: Build and validate candidate\n"
validation_env = "#{validate}        if: steps.existing-work.outputs.proceed == 'true'\n        shell: bash\n        env:\n"
initial = "      - name: Set up Go\n        uses: "
sha = workflow[/#{Regexp.escape(initial)}actions\/setup-go@([0-9a-f]{40})/, 1]
abort "could not locate initial setup action" unless sha

mutations = [
  ["job error suppression", job, "#{job}    continue-on-error: true\n", "remediation job must fail closed"],
  ["job error suppression expression", job, "#{job}    continue-on-error: ${{ always() }}\n", "remediation job must fail closed"],
  ["setup error suppression", setup, "#{setup}        continue-on-error: true\n", "candidate setup must fail closed"],
  ["setup error suppression expression", setup, "#{setup}        continue-on-error: ${{ always() }}\n", "candidate setup must fail closed"],
  ["validation error suppression", validate, "#{validate}        continue-on-error: true\n", "candidate validation must fail closed"],
  ["validation error suppression", validate, "#{validate}        continue-on-error: ${{ always() }}\n", "candidate validation must fail closed"],
  ["workflow toolchain override", "env:\n  PR_MARKER:", "env:\n  GOTOOLCHAIN: auto\n  PR_MARKER:", "workflow GOTOOLCHAIN must be local"],
  ["dynamic workflow environment", "env:\n  PR_MARKER: \"<!-- octostate-go-toolchain-remediation:v1 -->\"\n", "env: ${{ fromJSON('{}') }}\n", "workflow environment must be a mapping"],
  ["job toolchain override", job, "#{job}    env:\n      GOTOOLCHAIN: auto\n", "job GOTOOLCHAIN must be local"],
  ["setup toolchain override", setup, "#{setup}        env:\n          GOTOOLCHAIN: auto\n", "step GOTOOLCHAIN must be local"],
  ["validation toolchain override", validation_env, "#{validation_env}          GOTOOLCHAIN: auto\n", "step GOTOOLCHAIN must be local"],
  ["shell toolchain override", "          git switch --detach \"$base_sha\"\n", "          echo 'GOTOOLCHAIN=auto' >> \"$GITHUB_ENV\"\n          git switch --detach \"$base_sha\"\n", "run steps must not change GOTOOLCHAIN"],
  ["shell unset", "          git switch --detach \"$base_sha\"\n", "          unset GOTOOLCHAIN\n          git switch --detach \"$base_sha\"\n", "run steps must not change GOTOOLCHAIN"],
  ["shell quoted unset", "          git switch --detach \"$base_sha\"\n", "          unset \"GOTOOLCHAIN\"\n          git switch --detach \"$base_sha\"\n", "run steps must not change GOTOOLCHAIN"],
  ["shell multi-operand unset", "          git switch --detach \"$base_sha\"\n", "          unset FOO GOTOOLCHAIN\n          git switch --detach \"$base_sha\"\n", "run steps must not change GOTOOLCHAIN"],
  ["shell env unset", "          git switch --detach \"$base_sha\"\n", "          env -u GOTOOLCHAIN go version\n          git switch --detach \"$base_sha\"\n", "run steps must not change GOTOOLCHAIN"],
  ["shell compact env unset", "          go test ./...\n", "          env -uGOTOOLCHAIN go test ./...\n", "run steps must not change GOTOOLCHAIN"],
  ["shell long env unset", "          go test ./...\n", "          env --unset=GOTOOLCHAIN go test ./...\n", "run steps must not change GOTOOLCHAIN"],
  ["shell multiline environment file", "          git switch --detach \"$base_sha\"\n", "          cat >> \"$GITHUB_ENV\" <<'EOF'\n          GOTOOLCHAIN<<END\n          auto\n          END\n          EOF\n          git switch --detach \"$base_sha\"\n", "run steps must not change GOTOOLCHAIN"],
  ["shell go env override", "          git switch --detach \"$base_sha\"\n", "          go env -w GOTOOLCHAIN=auto\n          git switch --detach \"$base_sha\"\n", "run steps must not change GOTOOLCHAIN"],
  ["initial version file", "          go-version-file: go.mod\n", "          go-version: '1.26.11'\n", "initial Go setup must use go.mod and caching"],
  ["initial cache", "          go-version-file: go.mod\n          cache: true\n", "          go-version-file: go.mod\n          cache: false\n", "initial Go setup must use go.mod and caching"],
  ["initial action pin", "#{initial}actions/setup-go@#{sha}", "#{initial}actions/setup-go@#{'0' * 40}", "initial and candidate setup-go pins must match"]
]

mutations.each do |name, before, after, diagnostic|
  changed = replace_once(workflow, before, after)
  abort "mutation did not change #{name}" if changed == workflow
  check_fixture(changed, diagnostic)
end

initial_block = workflow[/^      - name: Set up Go\n(?: {8,}.*\n)+\n/]
abort "could not locate initial setup block" unless initial_block
reordered = replace_once(workflow, initial_block, "")
check_fixture(replace_once(reordered, validate, "#{initial_block}#{validate}"), "initial Go setup must precede candidate setup")

check_fixture(replace_once(workflow, setup, "#{setup}        continue-on-error: false\n"))
check_fixture(replace_once(workflow, validate, "#{validate}        continue-on-error: false\n"))
check_fixture(replace_once(workflow, job, "#{job}    continue-on-error: false\n"))
check_fixture(replace_once(workflow, "env:\n  PR_MARKER:", "env:\n  GOTOOLCHAIN: local\n  PR_MARKER:"))
check_fixture(replace_once(workflow, setup, "#{setup}        env:\n          GOTOOLCHAIN: local\n"))

Tempfile.create("remediation-side-effect") do |sentinel|
  File.unlink(sentinel.path)
  guard = "          actual_go_version=\"$(go env GOVERSION)\"\n"
  injected = replace_once(workflow, guard, "          touch #{sentinel.path}\n#{guard}")
  check_fixture(injected)
  abort "fixture shell unexpectedly executed" if File.exist?(sentinel.path)
end

puts "go toolchain remediation routing mutation tests passed"
