# Documentation links

Two checks cover links in `README.md`, `CONTRIBUTING.md`, `AGENTS.md`, and
tracked Markdown under `docs/`.

The internal check is offline and runs on pull requests and on `main`. The
external check is a separate weekly workflow. It is not a required pull-request
or release check, and a pull request does not send those HTTP requests.

## Tool choice

[Lychee](https://github.com/lycheeverse/lychee) (Apache-2.0 OR MIT) can check
files offline and can check fragments. Its heading ids are not a reliable match
for GitHub's slugger: punctuation, emoji, duplicate `-1` suffixes, and the
visible text of a heading that contains a link all need the same rules GitHub
uses. Pinning it would also mean downloading a binary in CI.
[markdown-link-check](https://github.com/tcort/markdown-link-check) (ISC) is
built around network fetches and does not check local GitHub anchors offline.

This repository already runs small Ruby checks from the CI `actionlint` job,
using the standard library and a paired test file. `check-doc-links.rb` follows
that pattern. No extra package is installed.

A maintained Markdown parser package would still need repository-specific
policy for GitHub slugs, tracked-file scope, and offline CI. This repository
does not otherwise install a Ruby Markdown gem, and the required check must
stay offline with no new package download. The checker therefore uses the
standard library only. The supported syntax is the subset documented below,
not every GitHub Flavored Markdown construct.

Heading ids follow [github-slugger 2.0.0](https://github.com/Flet/github-slugger):
lowercase the visible heading, drop characters other than letters, marks,
numbers, connector punctuation such as `_`, spaces, and hyphens, then replace
each space with a hyphen. Hyphens are not collapsed, so `foo & bar` becomes
`foo--bar`. The first repeated heading is unsuffixed; the next are `-1`, `-2`,
and so on, skipping an id that an earlier heading already took. That is the
same counter github-slugger uses. The visible heading text drops inline code
markers, emphasis markers, images, and link URLs before slugging, which is
what GitHub's rendered heading does. The checker does not vendor slugger's
generated Unicode table, so a heading made only of rare symbols can differ.

## Internal check

From the repository root:

```bash
ruby .github/scripts/check-doc-links.rb
ruby .github/scripts/check-doc-links.test.rb
```

The checker reads tracked files with `git ls-files`. A fixture directory that
is not a Git repository is scanned from `README.md`, `CONTRIBUTING.md`,
`AGENTS.md`, and `docs/**/*.md` instead. Pass a directory to check that tree:

```bash
ruby .github/scripts/check-doc-links.rb path/to/tree
```

A failure is one line on stderr, with the source file, line, reason, and
target, and the process exits 1:

```text
docs/example.md:12: missing file: nope.md
docs/example.md:14: missing heading anchor: other.md#missing
```

Stdout is empty. The check does not resolve DNS names or open sockets.
Other reasons are `link escapes repository` and `invalid link encoding`.

It checks Markdown link destinations, image destinations, reference-link
definitions, angle-bracket autolinks, and `href` / `src` on `<a>` and `<img>`.
`http` and `https` URLs, including angle-bracket autolinks, are left to the
external check. A bare URL that is not wrapped in `<>` is not collected. A
leading `/` is resolved from the repository root, matching GitHub. `.` and `..`
are resolved from the file that contains the link and must stay inside the
repository. Percent-encoding is decoded. `+` is not treated as a space. An
empty fragment points at the top of the file. `#L10` and `#L10-L20` are
accepted on non-Markdown files as GitHub line anchors.

The tests construct temporary trees for a missing path, a missing same-file
anchor, a missing cross-file anchor, valid files, images, duplicates, encoded
paths and fragments, and links inside fenced, indented, and inline code.
They also cover a fence in a blockquote, a fence in a nested list, and a
multi-line HTML comment, each followed by a real prose link.

### Limitations

- Only ATX headings (`# Title`) are anchors. A setext underline is not.
- Fenced code, indented code, and inline code are ignored. At the top level,
  an indented code block is a line of four or more spaces after a blank line.
  Inside a list, code starts four spaces past the list item's text, so a
  continuation paragraph is still checked. A fence may be indented up to three
  spaces past the current list item, including a nested list, and a fence
  inside a blockquote is recognized after the `>` markers.
- HTML comments are ignored, including a comment that spans lines. A comment
  marker inside inline code, a fenced code block, or an indented code block
  does not start a comment.
- Reference definitions are checked where the URL is written. An undefined
  `[label]` is ordinary text, not a broken link.
- Destinations are read from a single line. Backslash escapes in a destination
  are not unescaped.
- HTML checking is limited to `href` and `src` on `<a>` and `<img>`.
- Bare `http` and `https` URLs are not links for either checker. Only Markdown
  destinations and angle-bracket autolinks are collected.
- Fragments must match the lowercase slug exactly.

## External check

`.github/workflows/docs-external-links.yml` runs on a Monday schedule and on
`workflow_dispatch`. The schedule runs on the default branch. The workflow
token is `contents: read`. Actions are pinned to full commit SHAs. There are
no secrets. One run is allowed at a time, and a new run does not cancel the
current one.

The job writes the same report to the step summary and to stdout. It exits 1
only when a link is a confirmed persistent failure. Inconclusive results do
not fail the job.

Locally, the classification tests do not use the network:

```bash
ruby .github/scripts/check-external-doc-links.test.rb
```

`ruby .github/scripts/check-external-doc-links.rb` performs the live requests.
Do not treat that command as part of pull-request validation.

### Classification

| Result | Meaning | Fails the job |
| --- | --- | --- |
| OK | Final response is 2xx and was not redirected | No |
| Redirect | Redirects ended on 2xx | No |
| Persistent | 404 or 410, confirmed by one later request of the same URL | Yes |
| Inconclusive | Anything else that was requested: 401, 403, 429, other 4xx, 5xx, timeout, TLS, connection, DNS, a mixed confirmation, or the time budget | No |
| Excluded | Not requested | No |

Fragments are not sent and are not checked. A 200 does not prove that a
heading on that page exists. The checker reads at most 512 bytes of a
response and then closes the connection. It does not drain the rest of the
body. Response bodies are not stored or printed.

A 404 or 410 is not persistent on the first response. The checker waits one
short backoff and requests the same URL again. It is persistent only when
that confirmation is also 404 or 410. If the confirmation is 2xx, the link is
OK, or a redirect when the first response followed a redirect. Any other
confirmation, including 401, 403, a timeout, or a redirect, is inconclusive
and does not fail the job. The confirmation uses the same host gate as the
first request. A 429 on confirmation blocks later requests to that host, and
a confirmation timeout, TLS error, or connection error counts toward the
soft-failure limit.

Reports redact URL secrets. Userinfo is removed. The whole query is replaced
with `?<redacted>` and the whole fragment with `#<redacted>`, including a
query that has no `=`. A server-supplied redirect destination is reported
only as its origin: scheme, host, and a non-default port. Source file and
line stay in the report, in both stdout and the job summary.

Retries apply to timeouts and to 408, 500, 502, 503, and 504. There are three
attempts, with a short backoff capped at two seconds. 429 is not retried.
The first 429 stops later requests to that host. Two links on the same host
that end in a connection, timeout, or TLS error stop later requests to that
host. Requests already in flight can still finish. Other inconclusive
statuses do not skip the host.

The run budget uses a monotonic clock. The deadline is checked before DNS
resolution and before each request, retry, and confirmation. DNS, connect
timeout, read timeout, and backoff are capped by the remaining time. Each
HTTP request is also limited to the remaining wall-clock time. That limit
covers TCP and TLS connection setup as well as the request and response. A
trickling response cannot extend the request by resetting the read timeout.
When the deadline expires during connection setup, the request is not sent.
When it expires later, the connection is closed. In both cases the URL is
inconclusive with `budget exhausted`. After the deadline, queued URLs are
inconclusive and no further DNS or HTTP request is made.

Bounds, per run:

- 4 concurrent requests
- 10 second connect timeout and 10 second read timeout, each capped by the remaining budget
- at most 5 redirects
- 8 minute budget inside a 10 minute job
- ports 80 and 443 only
- `User-Agent` is `octostate-docs-link-monitor/1.0`

### Exclusions

These are not requested:

- schemes other than `http` and `https`
- a username or password in the URL
- a missing host, or a host that is all digits or a `0x` integer
- a port other than 80 for `http` or 443 for `https`
- `localhost`, `localhost.localdomain`, and names ending in `.localhost`,
  `.local`, `.internal`, or `.localdomain`
- an address that is loopback, private, link-local, CGNAT (`100.64.0.0/10`),
  multicast, the `0.0.0.0/8` or `240.0.0.0/4` ranges, documentation space
  (`192.0.2.0/24`, `198.51.100.0/24`, `203.0.113.0/24`, `198.18.0.0/15`,
  `2001:db8::/32`), IPv4-mapped to one of those, or otherwise not a public
  unicast address

The name is resolved before each request, including redirects and retries.
If any answer is non-public, the URL is excluded. The connection then uses
one validated public address directly. The original hostname is kept for the
`Host` header, TLS SNI, and certificate verification. Environment proxy
settings are ignored, so a proxy cannot replace that address check. A later
resolution that returns a different or private address is checked again
before the next connection. A redirect is checked the same way and is not
followed when the next target is excluded.

### Triage

Open the job summary.

- Persistent rows are broken public links. Fix or remove the Markdown reference
  and include the source file and line.
- Redirect rows are working links that moved. Update them when the target is
  stable. They do not fail the job.
- Inconclusive rows are not evidence that the link is wrong. Rerun the
  workflow later, or open the URL manually. Do not copy response bodies into
  an issue.
- Excluded rows were not requested. A documentation link to a private or
  credentialed URL should be rewritten; the monitor will not fetch it.

### Actions Watcher

This workflow is not on the Actions Watcher allowlist, and this change does
not add it. Watcher membership is the allowlist in
[`.github/workflows/actions-watcher.yml`](../../.github/workflows/actions-watcher.yml)
and the matching Go list checked by
`.github/scripts/check-actions-watcher-routing.rb`. Adding a workflow changes
which failures open incidents (#370, #398) and needs a separate maintainer
decision.

If maintainers want that later: add `Documentation external links` only after
accepting that a red run opens an incident. Inconclusive results already exit
0, so they would not open one. A persistent 404 or 410, or a job that times
out, would. Do not widen the watcher's permissions or incident rules in order
to special-case this report.
