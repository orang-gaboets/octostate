#!/usr/bin/env ruby

require "open3"
require "tempfile"

ROOT = File.expand_path("../..", __dir__)
CHECKER = File.join(ROOT, ".github/scripts/check-actions-watcher-routing.rb")
WORKFLOW = File.join(ROOT, ".github/workflows/actions-watcher.yml")

workflow = File.read(WORKFLOW)

mutations = {
  "push trigger" => workflow.sub("on:\n", "on:\n  push:\n    branches: [main]\n"),
  "workflow allowlist" => workflow.sub("      - CI\n", ""),
  "source branch filter" => workflow.sub("    branches:\n      - main\n", "    branches: []\n"),
  "completed event filter" => workflow.sub("    types:\n      - completed\n", "    types:\n      - requested\n"),
  "App write scope" => workflow.sub("          permission-issues: write", "          permission-issues: read"),
  "repository scope" => workflow.sub("          repositories: octostate", "          repositories: another-repo"),
  "checkout action identity" => workflow.sub("actions/checkout@", "other/checkout@"),
  "setup-go action identity" => workflow.sub("actions/setup-go@", "other/setup-go@"),
  "App-token action identity" => workflow.sub("actions/create-github-app-token@", "other/create-github-app-token@"),
  "checkout ref" => workflow.sub("          ref: main", '          ref: "${{ github.ref }}"'),
  "event source filter" => workflow.sub("github.event.workflow_run.event)", "github.event.workflow_run.event) || true")
}

mutations.each do |name, changed|
  Tempfile.create(["actions-watcher", ".yml"]) do |file|
    file.write(changed)
    file.flush
    _stdout, stderr, status = Open3.capture3(
      { "ACTIONS_WATCHER_WORKFLOW_PATH" => file.path },
      "ruby", CHECKER,
      chdir: ROOT
    )
    abort "checker accepted changed #{name}" if status.success?
    abort "checker did not report changed #{name}" unless stderr.include?("FAIL:")
  end
end

actions = {
  "checkout" => "actions/checkout",
  "setup-go" => "actions/setup-go",
  "App-token" => "actions/create-github-app-token"
}
actions.each do |name, action|
  revision = workflow[/#{Regexp.escape(action)}@([0-9a-f]{40})/, 1]
  abort "could not find immutable #{name} revision" unless revision
  updated = workflow.sub("#{action}@#{revision}", "#{action}@0123456789abcdef0123456789abcdef01234567")
  abort "could not prepare #{name} revision update" if updated == workflow
  Tempfile.create(["actions-watcher", ".yml"]) do |file|
    file.write(updated)
    file.flush
    _stdout, stderr, status = Open3.capture3(
      { "ACTIONS_WATCHER_WORKFLOW_PATH" => file.path },
      "ruby", CHECKER,
      chdir: ROOT
    )
    abort "checker rejected immutable #{name} revision update: #{stderr}" unless status.success?
  end
end

puts "actions watcher routing checker tests passed"
