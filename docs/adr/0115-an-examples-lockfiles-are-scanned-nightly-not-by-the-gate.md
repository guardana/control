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

- **The gate's lockfile advisory scan reads everything outside `examples/`.**
  `make security` runs `scripts/scan-repo-files.sh` (secret scan over the whole
  tree, then `osv-scanner` outside `examples/`), and its last line names the
  lockfiles read and those under `examples/` not read; the
  `Dependency advisories` job of `security.yml` runs
  `scripts/scan-repo-files.sh --advisories product` over the same lockfiles
  without `gitleaks`.
- **The nightly run reads `examples/`.** Its job runs
  `scripts/scan-repo-files.sh --advisories examples`, as
  `make security-examples` does. A red night is reported through the issue the
  nightly run already opens.
- **A pull request that changes `examples/**`,
  `.github/workflows/examples.yml`, `scripts/scan-repo-files.sh` or
  `scripts/lib/repo-files.sh` runs that scan in `examples.yml`.**
- **`govulncheck` keeps reading every module, examples included.** It fails only
  on a vulnerability in code that is called.
- **The secret scan keeps reading every file.**

## Security / compatibility impact

No product code and no contract changes. The gate's lockfile advisory scan no
longer refuses an advisory against what an example pins (`govulncheck` still
refuses a vulnerability in Go code an example calls). Someone who follows an example can install a
package with a known advisory until the example is changed.

Each scope fails when it holds no lockfile, when the scanner did not name one of
its lockfiles as read, and when the scanner found no package in one. In the
gate and `product` scopes, the script also fails if `osv-scanner` reports
reading a file under `examples/`.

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
the maintainer run `make security-examples` on the release commit and name an
open advisory in the release's notes.

A lockfile that exists only for an example, or pins third-party software that
only an example runs, belongs under `examples/`. One outside it is in the
gate's scope, whatever it pins.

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
  holding no package" fail if the examples scope succeeds when a lockfile is
  skipped or yields no packages.

`TestTheExamplesAreScannedOutsideTheGate` in `internal/docscheck` fails if the
nightly job or the pull request's job is gone, can be skipped or masked, or runs
another command. `TestNightlyReportJobWaitsAndMayReport` holds the report to
waiting for the nightly job. The nightly job runs the advisory scan against
the repository's own `examples/` lockfiles.
