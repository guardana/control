# Releasing

`.github/workflows/release.yml` builds, signs and publishes every release.
Laptops upload no assets. Before `1.0`, release every one to three changes.
From `1.0`, release Mondays, with urgent fixes out of turn. Each release
requires a non-author to review all changes since the last release
([ADR-0052](docs/adr/0052-a-change-is-gated-on-its-pull-request.md)).

## Cutting a release

1. Match `docs/status.md` to candidate command and test runs. Move built
   work from `planned`. Promote `experimental` only when every
   [ADR-0104](docs/adr/0104-a-component-is-promoted-by-a-checklist-whose-evidence-the-gate-resolves.md)
   checklist item has evidence and a reviewer confirms each test asserts its
   item. Otherwise name the blocking item. Record proof and remaining limits.
2. Update `README.md`, `site/index.html` and affected pages to match.
   Remove delivered roadmap/backlog tasks. Keep unfinished tasks `planned`.
   Run `make docs-gen`.
3. Add `## [X.Y.Z] - YYYY-MM-DD` to `CHANGELOG.md` from
   `scripts/release-notes.sh vX.Y.Z`. Missing, undated or empty notes block
   release. Set the version in `scripts/typescript/manifest.json` and, as
   `1.2.3rc1`, `clients/python/pyproject.toml`; run `uv lock` there. Say in
   the notes and `clients/typescript/README.md` whether npm has the client.
   Name in the notes each advisory the newest nightly run's `examples` job,
   or `make security-examples`, reports.
4. Run `scripts/gate-commit.sh` on the commit's export with empty caches.
   Run `make release-snapshot`, `make check-demo-archive` and
   `make check-offline-archive` (isolated on Linux) on that commit.
   The admin pushes to `main`.
5. After CI and Security pass, tag the commit and push:

   ```sh
   version=X.Y.Z
   git tag -a "v${version}" -m "Guardana Control ${version}"
   git push origin "v${version}"
   ```

6. In Review deployments, approve Release (`release`), then uploads
   (`pypi`, `npm`).
   Only maintainers or admins may push `v*` tags or approve.
7. After publication, set `"released"` in `docs/docs.json`, regenerate and
   open a pull request. Verify live version, labels and links.

Use `X.Y.Z`, with preview suffixes like `-rc.1`.

## What the workflow does

1. Builds and attests both clients. Drafts with `scripts/draft-release.sh`.
2. Builds three binaries for Linux and macOS on amd64 and arm64.
   `checksums.txt` lists each platform's archive and demo archive, both with
   CycloneDX bills of materials.
3. Cosign signs checksums keylessly.
4. Pushes only the nonroot gateway to `ghcr.io/guardana/control-gateway`
   as `sha-<commit>` for linux/amd64 and linux/arm64.
5. Scans all archive and image binaries with `scripts/scan-binaries.sh`.
6. Runs the demo without Go on `PATH`. Checks archives offline. Attests all
   files. Signs and attests the image.
7. Verifies downloads. Version-tags verified image. Publishes draft with
   image digest.
8. Afterward, separately rerunnable PyPI and npm jobs upload and reread
   clients. Empty or unset `NPM_TRUSTED_PUBLISHER` skips npm; `ready`
   publishes; otherwise release fails.

Known-vulnerable symbols, even unused, and unavailable scans block release.
Release requires `main`'s head to pass CI, Security and the newest CodeQL
analysis. Image tagging and Publish recheck this.
Uploads check only the tagged commit's runs.
Pre-Publish failures leave at most a draft and staging/version image tags.
Delete them, fix the cause and release the next version. Publish requires one
draft with exactly the verified files and reads back files, tag and notes. On
mismatch, the release stays public; Publish prints the steps.

## A dry run

Run from `main` with the intended tag to check gate and notes, build, scan and
run unsigned snapshot archives and image, build the npm package and publish
only the Python client, to TestPyPI.
`make release-snapshot` and `make scan-binaries` need Docker and a clean tree,
skipping gate and notes.

## npm

`NODE_VERSION`'s npm, 11.15.0 or later, publishes `@guardana/control` without a
token. Once, a day before a tag:

```sh
# 1. On npmjs.com: two-factor authentication for your account, then the free
#    organization guardana, requiring it of its members.
# 2. The environment npm. A job that names an absent one creates it, with no
#    approval asked, so it comes before step 5.
CONFIRM=i-understand scripts/github-bootstrap.sh
scripts/github-settings-check.sh
# 3. The package, which a trusted publisher needs first. Staging uses a version
#    up: stage a development version, never the one to be released.
scripts/build-typescript-dist.sh "$HOME/npm-first" X.Y.Z-dev.0
npm login
npm stage publish "$HOME/npm-first/guardana-control-X.Y.Z-dev.0.tgz" --tag next
npm stage list @guardana/control
npm stage approve <stage-id>
npm logout
# 4. On npmjs.com, the package's settings: a GitHub Actions trusted publisher,
#    organization guardana, repository control, workflow release.yml,
#    environment npm, npm publish allowed. npm checks nothing when you save,
#    and the publisher expires unless a publish succeeds within two days.
# 5. The release publishes from now on. Without the variable the npm job is
#    skipped and the run's summary says the package is not published. That tag
#    cannot reach npm later: the next release is the first one there.
gh variable set NPM_TRUSTED_PUBLISHER --repo guardana/control --body ready
# 6. After the first release, under Publishing access: require two-factor
#    authentication and disallow tokens.
```

Previews go under dist-tag `next`. After a failed upload, or to check:

```sh
npm view @guardana/control@X.Y.Z dist --json
# No such version: fix the cause and rerun the npm job alone, within 30 days.
# "Re-run all jobs" starts the release job, which refuses a tag that has its
# release, so the npm job never starts.
# Another digest than the job printed, or no provenance: npm never takes the
# version again. Release the next patch, correct the notes by hand, and:
npm login
npm deprecate @guardana/control@X.Y.Z "<reason>"
npm logout

# In an empty directory; "verified" must name the package.
npm init -y
npm install @guardana/control@X.Y.Z
npm audit signatures --json --include-attestations

npm pack @guardana/control@X.Y.Z
gh attestation verify guardana-control-X.Y.Z.tgz \
  --repo guardana/control \
  --cert-identity "https://github.com/guardana/control/.github/workflows/release.yml@refs/tags/vX.Y.Z" \
  --source-ref refs/tags/vX.Y.Z --deny-self-hosted-runners
```

## A tag never moves

Never delete, move or reuse published tags or replace release files.
Name broken releases in the next version's changelog.

## Checking a download

For `v0.1.0-alpha`, download the archive, `checksums.txt` and
`checksums.txt.sigstore.json`.

```sh
sha256sum --ignore-missing -c checksums.txt
# On macOS: shasum -a 256 --ignore-missing -c checksums.txt

cosign verify-blob checksums.txt \
  --bundle checksums.txt.sigstore.json \
  --certificate-identity "https://github.com/guardana/control/.github/workflows/release.yml@refs/tags/v0.1.0-alpha" \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com

gh attestation verify guardana-control_0.1.0-alpha_linux_amd64.tar.gz \
  --repo guardana/control \
  --cert-identity "https://github.com/guardana/control/.github/workflows/release.yml@refs/tags/v0.1.0-alpha" \
  --source-ref refs/tags/v0.1.0-alpha --deny-self-hosted-runners
```

Signature and attestation bind the archive to the workflow and tag.

## Checking the image

Writers can overwrite registry tags or release notes. Verify the `vX.Y.Z`
notes' digest.

```sh
tag=vX.Y.Z
image=ghcr.io/guardana/control-gateway@sha256:<the digest in the release notes>

# cosign v3 or later; the signature is on the index only.
cosign verify "$image" \
  --certificate-identity "https://github.com/guardana/control/.github/workflows/release.yml@refs/tags/${tag}" \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com

gh attestation verify "oci://$image" \
  --repo guardana/control \
  --cert-identity "https://github.com/guardana/control/.github/workflows/release.yml@refs/tags/${tag}" \
  --source-ref "refs/tags/${tag}" --deny-self-hosted-runners
```
