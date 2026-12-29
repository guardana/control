# ADR-0098: A TypeScript client checks the digest and the enforcement API with no dependency

Status: accepted
Date: 2026-12-08

Amends
[ADR-0053](0053-a-python-client-of-the-enforcement-api-in-this-repository.md)
on where a second client goes and what gates it.

Amended on 2026-12-28, at the end: the release builds an npm package and
has a separate job to publish it.

## Context

An approval binds to one exact digest, so every implementation must compute
the same digest from the same action. A second implementation in another
language, held to the same vectors, catches a vector that only one
implementation's reading satisfies. The backlog asked for that second
implementation; this record delivers it.

## Decision

- Put the client in `clients/typescript/`, outside the Go module and beside
  `clients/python/`. Its `package.json` holds only `{"private": true, "type":
  "module"}`. Use it from the repository with no dependency, lockfile,
  build step or compiler. Build the npm package separately.
- Run on Node.js 24.19.0, pinned in `scripts/tool-versions.env` with the
  `linux-x64` archive's SHA-256; CI downloads it by version and digest. Node
  24 strips TypeScript types itself (`process.features.typescript` reads
  `"strip"`), and syntax that cannot be stripped, such as `enum`, fails to
  load. Tests run with `node --test`.
- In `src/digest.ts`, implement `digest_v1` (the canonical action digest), the
  arguments hash and the approval binding, with a strict JSON parser,
  canonical JSON, protojson reading for the v1 envelope and Unicode 17.0.0
  simple case folding carried as a table. Refuse member names that fold
  together, as in Go.
- In `src/client.ts`, implement an enforcement API client over the plane's
  Unix socket with the Python client's rules: one call admits a tool call,
  runs the tool only with the authorized bytes when the answer is `EXECUTE`,
  and closes with one `complete` or one `abort`. Refuse a malformed answer and
  send nothing more.
- Run `make check-typescript` inside `make quality` (which CI runs on every
  pull request) and in the release's cold gate.

## Security / compatibility impact

The client cooperates rather than enforces, as the Python client does, because
the agent's own process runs it. Nothing in it is in the plane's request path.
No secret or run token is printed.

The known differences from Go are refusals, not different digests: it refuses
an enum or int64 written as `1.0` or `1e3`, an int64 written as a quoted
exponent, and timestamp offsets `+24:00` and `+23:60`, which Go's protojson
reads.

A run token must be visible ASCII; a timeout must be from `1` to `2147483647`
milliseconds.

## Alternatives considered

- A package with npm dependencies and a lockfile: rejected to avoid a supply
  chain to audit for a check.
- The TypeScript compiler as a build step: rejected to avoid a dependency and
  a second artefact to keep in step.
- Publishing to npm now: needs a name, a release path and provenance first;
  left for later.

## Consequences

A second implementation is now checked against the shared vectors. Developer
machines need the pinned `node` first on `PATH` and the `npm` of the same
archive beside it for `make quality` and the release's cold gate.
`make bootstrap` checks `node` and never installs it. Release archives still
omit Node.js. There is no framework SDK, and the client does not verify
evidence trails (the Python client does).

## Validation

- `make check-typescript` runs every golden, number literal and
  refusal vector in `testdata/digest/`, every client case and answer vector in
  `testdata/enforce/`, and a test pinning the fold table to the same SHA-256
  as the Go fold test.
- The runner fails on any fixture no test ran, on a skipped test, or on an
  index that disagrees with its directory. The check refuses another `node`
  version, a dependency, an import from outside the project or from
  `node_modules`, a file the tests write into the tree, and syntax that cannot
  be stripped.
- `make check-typescript-probe` plants each of those failure conditions and
  requires `make check-typescript` to fail on each.

## Amendment: the release builds an npm package and a separate job publishes it

Dated 2026-12-28, in 0.25. This replaces the two decisions above against
a compiler as a build step and publishing to npm.

- Build `@guardana/control` with `scripts/build-typescript-dist.sh` from the
  sources the client's suite runs. Lock the compiler and its types by hash
  in `scripts/typescript/package-lock.json`. Install them in a scratch
  directory with install scripts off. Ship neither. Pack one `.js` and one
  `.d.ts` per source, the README and the licence, with no run-time dependency.
- Keep the client's own `package.json` private. Use
  `scripts/typescript/manifest.json` for the package. Refuse any member
  outside a fixed list, including a dependency.
- Run `make check-typescript-package` in `make quality`. It builds and packs
  the package, installs it without network access and runs the client's suite
  against the packed files. It publishes nothing. Unless cached, `npm` fetches
  the locked compiler from the public registry.

Before building, refuse a tag other than `v` followed by the manifest's
version. Build the package, record the archive's name and SHA-256 and SHA-512
digests and attest it in the next step, before drafting the release.

The maintainer sets up [npm](../../RELEASING.md#npm). The repository variable
`NPM_TRUSTED_PUBLISHER` grants nothing. Set to `ready`, it lets the `npm` job
run after the release is published. Unset, that job is skipped, the package is
still built and attested, and the run's summary says it is not published;
building and attesting still need `nodejs.org` and the npm registry. Any other
value stops the release before a build. A dry run builds this package and
sends it nowhere: npm has no test registry.

Declare the `npm` environment to admit only `v*` tags and require a
maintainer's approval. Use trusted publishing with the separate job's
identity, so nothing the release job runs can obtain an identity npm accepts.
The workflow names no stored secret.

In the `npm` job, verify the archive's attestation against the workflow, tag
and commit, recheck the released commit's gate runs, and pass the archive,
version and recorded digests to `scripts/publish-typescript-dist.sh`. Refuse
another archive or a manifest other than the committed one.

Send with `--provenance`, and a pre-release under the dist-tag `next`. If the
registry already holds the version, accept the same digest without sending
again and refuse another, so the job can run again alone. Read back until the
registry lists the version with the built digest and a provenance
attestation. This checks only that the attestation is listed, not which
workflow or tag it names.

npm refuses a lower version after a higher one unless given a dist-tag.
Only the job's 20-minute limit bounds a connection that never opens.
