# State backups release 0.24.0 wrote

`directory/backup` and `signed/backup` are the output of `state backup` of
release 0.24.0 (tag `v0.24.0`), byte for byte: one backup under each
authority, both with a manifest of version `0.2`. Beside each is what a
restore of it reads and the backup leaves out: the plane's configuration and,
for `directory`, its route.

`generate/backups_test.go` lays out two stopped planes with the release's own
writers and runs the release's own command on each. Neither plane keeps a run:
its runs directory is configured and absent, so no file here holds the digest
of a run's token. In an export of the tag:

```sh
go build -o "$BIN/control" ./cmd/guardana-control
cp "$HERE/generate/backups_test.go" internal/recovery/upgrade_backups_test.go
mkdir -m 700 /private/tmp/upgrade-0.24
TMPDIR=/private/tmp/upgrade-0.24 UPGRADE_BACKUPS="$OUT" CONTROL_BINARY="$BIN/control" \
  go test -run '^TestWriteUpgradeBackups$' -count=1 ./internal/recovery
rm -r /private/tmp/upgrade-0.24
```

`source` in a manifest names where the plane stood when it was backed up, which
is why the planes are laid out under that directory. `route/route.json` is
signed, and `route/route.pub` and the keys in `directory/plane.yaml` are the
public halves of keys that release's tests derive from fixed seeds; those in
`signed/plane.yaml` are placeholders. No file here holds a private key, a
credential or a token.

A new run gives other times and directory names; `upgrade024_test.go` names
the times.
