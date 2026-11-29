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
  "checkout ref" => workflow.sub("          ref: main", '          ref: "${{ github.ref }}"'),
  "non-SHA pin" => workflow.sub("actions/checkout@3d3c42e5aac5ba805825da76410c181273ba90b1", "actions/checkout@main"),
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

puts "actions watcher routing checker tests passed"
