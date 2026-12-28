# An observation log release 0.24.0 wrote

`observations/` is a log `observe import` of release 0.24.0 (tag `v0.24.0`)
wrote, byte for byte: a manifest of version `0.2` that names the log and its
kind, one import in a sealed segment, and in the live one that import's report
again and a second import.

The command seals a segment at 64 MiB and takes no other bound, so between the
two imports `generate/observations_test.go` has the release's own log, opened
with a bound of one byte, seal the first and write its report again. In an
export of the tag:

```sh
cp "$HERE/generate/observations_test.go" cmd/guardana-control/upgrade_observations_test.go
mkdir -m 700 "$OUT/observations"
UPGRADE_OBSERVATIONS="$OUT/observations" \
  go test -run '^TestWriteUpgradeObservations$' -count=1 ./cmd/guardana-control
```

A new run gives another log id and sealing time, which
`upgrade024_unix_test.go` names.
