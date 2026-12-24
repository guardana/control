# TypeScript client

Use `clients/typescript/` from a checkout with Node.js 24.19.0; it is not on
npm. It has no dependencies and no build: Node strips the types.

- `src/digest.ts` computes `digest_v1`, the arguments hash and approval
  binding. It rejects some spellings Go accepts, none changing the digest
  ([ADR-0098](../../docs/adr/0098-a-typescript-client-checks-the-digest-and-the-enforcement-api-with-no-dependency.md)).
- `src/client.ts` calls the enforcement API by the Python client's rules. Once
  its clock reaches the execution's expiry, `call` starts nothing and sends one
  abort. A caller of `admit` who starts the tool later compares `expiresAt`
  itself and sends that abort. Once the tool was entered, `call` never rejects;
  the tool's `NotSentError` aborts.
- `src/notice.ts` reads `notifier/v1alpha1` lines. A refusal names the member;
  an unknown kind or source is refused.
- `src/webhook.ts` checks one signed post statelessly with a 300-second
  window and constant-time `v1=` HMAC-SHA256 comparison. The receiver drops
  repeats by notice id.
- `src/sensor.ts` reads a source descriptor, derives the required observation
  id and builds one `observation-records` line from an ended span, with the
  importer's refusals.
- `src/detector.ts` and `src/dsse.ts` build `detector-batch/v1alpha1` DSSE
  envelopes signed over the PAE for authority-signed descriptors, without
  signing or verifying descriptors. Refusals use importer names.
- `src/stoproute.ts`, `src/stopsign.ts`, `src/stopline.ts`, `src/stoplist.ts`
  and `src/stopdocs.ts` judge `4.0` stop lists against `reaction-route/v1alpha4`
  and `3.0` against operator-signed `reaction-route/v1alpha3` routes, via an
  operators voucher, with lifts and both floors.
- `src/incident.ts` reads `incident-package/v1alpha1` packages and states each
  input.

The client cooperates, never enforces: the agent's own process runs it. It
prints no secret or run token. The Python client verifies evidence trails.

## Check the client

From the repository root, with that Node.js first on `PATH`; `make bootstrap`
checks it:

```sh
make check-typescript
make check-typescript-probe
```

The check runs the digest and enforcement vectors, every port suite case and
Unicode pins. Unrun or skipped cases, index mismatches, another Node version,
dependencies, outside imports, tree writes and unstrippable syntax fail it.
The probe plants 26 cases, each failing it.
