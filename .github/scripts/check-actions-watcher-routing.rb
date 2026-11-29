#!/usr/bin/env ruby

require "yaml"

workflow_path = ENV.fetch("ACTIONS_WATCHER_WORKFLOW_PATH", ".github/workflows/actions-watcher.yml")
workflow = YAML.safe_load(File.read(workflow_path), aliases: true)
source = File.read("internal/actionswatcher/incident.go")
triggers = workflow["on"] || workflow[true]
jobs = workflow.fetch("jobs")
job = jobs.fetch("reconcile")
steps = job.fetch("steps")

EXPECTED_WORKFLOWS = [
  "CI",
  "CodeQL Security",
  "Go vulnerability monitoring",
  "Go toolchain remediation",
  "Release Please",
  "Contributor showcase",
  "Trusted Live Integration"
].freeze

def require_check(condition, message)
  abort "FAIL: #{message}" unless condition
end

require_check(triggers.keys == ["workflow_run"], "workflow_run must be the only trigger")
require_check(
  triggers.fetch("workflow_run") == {
    "workflows" => EXPECTED_WORKFLOWS,
    "branches" => ["main"],
    "types" => ["completed"]
  },
  "workflow_run must filter completed main-branch runs from the monitored workflow allowlist"
)
EXPECTED_WORKFLOWS.each do |name|
  require_check(source.include?("\"#{name}\""), "workflow #{name.inspect} is absent from the Go allowlist")
end
require_check(workflow.fetch("permissions") == { "contents" => "read" }, "workflow token must remain read-only")
require_check(jobs.keys == ["reconcile"], "only the reconciliation job is allowed")
require_check(
  job["if"] == "github.ref == 'refs/heads/main' && contains(fromJSON('[\"push\",\"schedule\",\"workflow_dispatch\"]'), github.event.workflow_run.event)",
  "reconciliation must run on trusted main for approved source event types"
)
require_check(job["runs-on"] == "ubuntu-latest" && job["timeout-minutes"] == 5, "reconciliation runner or timeout changed")
require_check(job.fetch("permissions") == { "contents" => "read" }, "job token must remain read-only")
require_check(job.fetch("environment") == { "name" => "actions-watcher", "deployment" => false }, "protected watcher environment changed")
require_check(steps.map { |step| step["name"] } == [
  "Checkout trusted main", "Set up Go", "Create scoped watcher installation token", "Reconcile workflow incident"
], "workflow steps changed")

checkout, setup_go, app_token, command = steps
require_check(checkout["uses"] == "actions/checkout@3d3c42e5aac5ba805825da76410c181273ba90b1", "checkout revision changed")
require_check(checkout.fetch("with") == { "ref" => "main", "persist-credentials" => false }, "checkout must use trusted main without persisted credentials")
require_check(setup_go["uses"] == "actions/setup-go@d8cbb8045d7f43706b9177cceb36c1f91a6644d5", "setup-go revision changed")
require_check(setup_go.fetch("with") == { "go-version-file" => "go.mod", "cache" => true }, "setup-go inputs changed")
require_check(app_token["uses"] == "actions/create-github-app-token@f418cff399f7aef4c2f0ad47e25ca7a6abbdd6fc", "App-token action revision changed")
require_check(app_token.fetch("with") == {
  "client-id" => "${{ vars.ACTIONS_WATCHER_APP_CLIENT_ID }}",
  "private-key" => "${{ secrets.ACTIONS_WATCHER_PRIVATE_KEY }}",
  "owner" => "orang-gaboets",
  "repositories" => "octostate",
  "permission-actions" => "read",
  "permission-issues" => "write",
  "permission-metadata" => "read"
}, "App token must remain scoped to octostate with minimum permissions")
require_check(command["run"] == "go run ./cmd/actions-watcher", "workflow must invoke the reviewed watcher command")
require_check(command.fetch("env") == {
  "ACTIONS_WATCHER_APP_SLUG" => "${{ steps.app-token.outputs.app-slug }}",
  "ACTIONS_WATCHER_TOKEN" => "${{ steps.app-token.outputs.token }}",
  "GITHUB_API_URL" => "${{ github.api_url }}",
  "GITHUB_EVENT_NAME" => "${{ github.event_name }}",
  "GITHUB_EVENT_PATH" => "${{ github.event_path }}",
  "GITHUB_REF" => "${{ github.ref }}",
  "GITHUB_REPOSITORY" => "${{ github.repository }}",
  "GITHUB_REPOSITORY_ID" => "${{ github.repository_id }}"
}, "watcher command inputs changed")

references = File.read(workflow_path).scan(/^\s*uses:\s*([^\s#]+)/).flatten
require_check(references.all? { |reference| reference.match?(/^[^@]+@[0-9a-f]{40}$/) }, "all Actions must be pinned to full commit SHAs")

puts "actions watcher routing checks passed"
