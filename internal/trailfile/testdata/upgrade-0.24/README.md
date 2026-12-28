# An evidence trail release 0.24.0 wrote

`trail/` is a directory the collector of release 0.24.0 (tag `v0.24.0`) kept,
byte for byte: a manifest of version `0.1`, two sealed segments, a live one,
and the empty checkpoint log nested in it. The four events are those of
`testdata/otlp/events.jsonl`, sent over the collector's socket.

`collect` takes no `--segment-bytes` below 12 MiB, so
`generate/trail_test.go` starts the collector the command runs with a bound of
one byte for the first three events. The command itself then opens that
directory and appends the fourth. In an export of the tag:

```sh
cp "$HERE/generate/trail_test.go" cmd/guardana-gateway/upgrade_trail_test.go
UPGRADE_TRAIL="$OUT/trail" \
  go test -run '^TestWriteUpgradeTrail$' -count=1 ./cmd/guardana-gateway
```

A new run gives another sealing time, which `upgrade024_unix_test.go` names.
