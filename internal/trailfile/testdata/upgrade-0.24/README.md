# An evidence trail release 0.24.0 wrote

`trail/` is a directory the collector of release 0.24.0 (tag `v0.24.0`) kept,
byte for byte: a manifest of version `0.1`, two sealed segments, a live one,
and nested in it the checkpoint log, its manifest of version `0.2` and two
checkpoints live. All of it was sent over the collector's socket: first the
four events of `testdata/otlp/events.jsonl`, then a chain of two the release's
evidence builder sealed, and after each of the two the checkpoint its signer
signed over the chain as `plane-a`. The signing key is the one that release's
tests derive from a fixed seed.

`collect` takes no `--segment-bytes` below 12 MiB, so
`generate/trail_test.go` starts the collector the command runs with a bound of
one byte for the first three events. The command itself then opens that
directory and takes the rest. In an export of the tag:

```sh
cp "$HERE/generate/trail_test.go" cmd/guardana-gateway/upgrade_trail_test.go
UPGRADE_TRAIL="$OUT/trail" \
  go test -run '^TestWriteUpgradeTrail$' -count=1 ./cmd/guardana-gateway
```

A new run gives another sealing time, which `upgrade024_unix_test.go` names.
