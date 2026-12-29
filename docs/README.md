# Octostate documentation

Octostate is a GitHub organization operations CLI and GitOps engine. This
index points from common reader goals to the existing authoritative
documentation.

## New to Octostate?

- [Getting started](getting-started.md) — install Octostate, validate desired
  state, inspect a live plan, run preflight, and understand the optional apply
  and audit paths.
- [Project README](../README.md) — concise project overview and core mental
  model.

## Embedding Octostate in Go

- [Go API and consumer guide](go-api.md) — choose between CLI installation,
  Go-module embedding, and repository development, and understand the
  supported package and compatibility policy.

## Using the CLI

- [Config commands](cli/config.md) — validate, sync-from-live, plan, and apply
  desired state.
- [Audit commands](cli/audit.md) — pull actual-state snapshots and diff them
  offline.
- [Primitive commands](cli/primitives.md) — direct organization, repository,
  topic, team, and user operations.

## Upgrading Octostate

- [v1.4.0 compatibility notes](maintainers/v1.4.0-compatibility.md) — rewrite
  unkeyed `apply.Result` literals after the v1.4.0 field additions.
- [v1.3.0 compatibility notes](maintainers/v1.3.0-compatibility.md) — the Go
  version required for source builds and compatible reusable-workflow pins.
- [v1.2.0 compatibility notes](maintainers/v1.2.0-compatibility.md) — what users
  may need to change in existing configurations, scripts, or integrations when
  upgrading from v1.1.1 to v1.2.0.

## Understanding GitOps

- [GitOps overview](gitops/overview.md) — desired state, live planning,
  preflight, apply boundaries, snapshots, and offline diffing.
- [Config schema](gitops/config-schema.md) — the field-by-field
  `config/organization.yaml` contract.
- [GitOps architecture](gitops/architecture.md) — package ownership and
  command data flow.
- [Design decisions](design-decisions.md) - why the engine is declarative,
  scoped to one organization, incrementally adoptable, deterministic,
  plan-first, and conservative, and the tradeoffs of each choice.
- [Destructive reconciliation design](gitops/destructive-reconciliation.md) -
  why omission is report-only, the approaches to safe removal, and their
  status.

## Building control-repository automation

- [Control-repository integration](gitops/control-repo-integration.md) — the
  boundary between the engine and organization-specific workflow orchestration.

## Developing or maintaining Octostate

- [Development](maintainers/development.md) — local setup, checks, testing, and optional mutation testing.
- [Team membership removal offline harness](maintainers/team-membership-removal-harness.md) —
  Phase 1 local safety simulations and gates before any live work.
- [Code scanning and Code Quality](maintainers/code-scanning.md) — how
  repository-managed CodeQL security scanning and GitHub-managed Code Quality
  analysis differ, and how to triage a failure in each.
- [Live integration sandbox](maintainers/live-integration-sandbox.md) — the
  dedicated `octostate-test` sandbox contract, verification, and recovery.
- [Membership removal sandbox](maintainers/membership-removal-sandbox.md) —
  the isolated `octostate-integration-sandbox` manifest, allowlist, and
  runbook for #407.
- [Releases](maintainers/releases.md) — release automation and maintainer
  procedures.
- [Release readiness](maintainers/release-readiness.md) — release validation
  evidence and readiness checks.
- [Contributor showcase](maintainers/contributors.md) — how the generated
  README contributor section is maintained.
- [Actions Watcher](maintainers/actions-watcher.md) — event-only workflow
  incident tracking, its GitHub App setup, and its delivery limits.
- [Documentation links](maintainers/documentation-links.md) — offline checks
  for relative links and heading anchors, and the weekly external-link monitor.

## Contributing

See the [contribution guide](../CONTRIBUTING.md) for the issue-first workflow,
branch and pull-request conventions, and validation expectations.

## Reporting a vulnerability

See the repository’s [security policy](../SECURITY.md) for responsible
disclosure instructions.
