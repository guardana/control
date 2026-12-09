# TypeScript client

Use `clients/typescript/` from a repository checkout with Node.js 24.19.0. It
is not on npm. Node strips types directly. There are no dependencies or build
steps. Unstrippable syntax fails to load.

- `src/digest.ts` computes `digest_v1`, the arguments hash, and the approval
  binding, and refuses a few spellings Go accepts; none of them gives a
  different digest
  ([ADR-0098](../../docs/adr/0098-a-typescript-client-checks-the-digest-and-the-enforcement-api-with-no-dependency.md)
  lists them).
- `src/client.ts` calls the enforcement API over the plane's Unix socket using
  the Python client's rules.
- `src/notice.ts` reads `notifier/v1alpha1` lines and refuses unknown kinds or
  sources by name.
- `src/webhook.ts` checks one signed POST as a stateless receiver using a
  300-second window and a constant-time v1 HMAC-SHA256 comparison.
- `src/sensor.ts` builds `observation-records` lines from ended spans using
  the importer's observation id and refusal reasons.

The client cooperates rather than enforces, because the agent's own process
runs it. It prints no secret or run token. It leaves evidence trail
verification to the Python client.

## Check the client

Put Node.js 24.19.0 first on `PATH`; `make bootstrap` checks it and never
installs it. Run both commands from the repository root.

```sh
make check-typescript
make check-typescript-probe
```

`make check-typescript` runs 462 tests covering digest and enforcement
vectors, every notifier and sensor suite case, and the Unicode pins. It fails
on unrun cases, skipped tests, directory/index mismatches, the wrong Node
version, dependencies, external or `node_modules` imports, writes into the
tree, or unstrippable syntax.

`make check-typescript-probe` plants 23 cases and requires the check to fail
on each.
