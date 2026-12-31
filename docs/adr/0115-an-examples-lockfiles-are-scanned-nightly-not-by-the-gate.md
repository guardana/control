# ADR-0115: An example's lockfiles are scanned nightly, not by the gate

Status: accepted
Date: 2026-12-31

Amends [ADR-0062](0062-the-gate-is-guarded-at-its-entry-points-and-fuzzed-at-night.md):
the nightly run also reads the lockfiles under `examples/`.

## Context

The gate's dependency scan read every `go.mod`, `uv.lock` and
`package-lock.json` in the tree. An example's lockfile pins another party's
software, which no release ships. An advisory against one of those packages
turned every open pull request and a release commit red, although nothing the
project ships had changed.

## Decision

The scope is a directory, `examples/` at the root of the repository.

- **The gate reads everything outside `examples/`.** `make security` and the
  `Dependency advisories` job of `security.yml` run one script,
  `scripts/scan-repo-files.sh`, over the same files. Its last line names the
  lockfiles it read and those under `examples/` it did not read.
- **The nightly run reads `examples/`.** `make security-examples` runs the same
  script with the same settings. A red night is reported through the issue the
  nightly run already opens.
- **A pull request that changes a file under `examples/` is read in that scope**
  when it is opened and on each push, by `examples.yml`. An example's own
  change is judged before it merges.
- **`govulncheck` keeps reading every module, examples included.** It fails only
  on a vulnerability in code that is called.
- **The secret scan keeps reading every file.**

## Security / compatibility impact

No product code and no contract changes. The gate no longer refuses an advisory
against what an example pins. Someone who follows an example can install a
package with a known advisory until the example is changed.

Each scope fails when it holds no lockfile, when the scanner did not name one of
its lockfiles as read, and when the scanner found no package in one. A gate
whose scanner read a file under `examples/` fails too.

`examples.yml` runs only when its paths change, so it is not a required check.
A maintainer reads it before merging.

## Alternatives considered

- A list of lockfiles for each scope: it drifts when an example is added, and
  nothing fails.
- Advisories in the examples as warnings inside the gate: a check that reports
  and never fails.
- No lockfiles for the examples: the install a guide describes would no longer
  be reproducible.

## Consequences

An advisory against an example is known within a day, not at the next push. A
release can ship while one is open, so [RELEASING.md](../../RELEASING.md) has
the maintainer read the newest nightly run before the tag and name an open one
in the release's notes.

A lockfile that pins example or third-party software belongs under `examples/`.
One outside it is in the gate's scope, whatever it pins.

## Validation

`make scan-repo-files-probe`, part of `make quality`, runs the script over
planted trees. The cases that hold this record:

- "the gate leaves examples/ out" and "the product scope, with no gitleaks"
  fail if the scanner is handed `examples/`; "the gate's scanner read
  examples/" fails if a read there passes.
- "a planted secret under examples/" fails if the secret scan narrows.
- "no lockfile under examples/" and "lockfiles under examples/ alone" fail if a
  scope with nothing to read passes.
- "an example's lockfile left unread" and "an example's lockfile read as
  holding no package" fail if the examples scope passes over a lockfile.

`TestTheExamplesAreScannedOutsideTheGate` in `internal/docscheck` fails if the
nightly job or the pull request's job is gone, can be skipped or masked, or runs
another command. `TestNightlyReportJobWaitsAndMayReport` holds the report to
waiting for the nightly job. The nightly job is the check of the examples
themselves.
