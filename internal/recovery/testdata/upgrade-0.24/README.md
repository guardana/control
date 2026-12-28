# State backups release 0.24.0 wrote

`directory/backup` and `signed/backup` are the output of `state backup` of
release 0.24.0 (tag `v0.24.0`), byte for byte, one under each authority. Beside
each stands what a reader needs and the backup leaves out.

| Files | Made by |
|---|---|
| `signed`, the pause file | the release's `pause init` and `pause add` |
| `signed`, the stop list | the release's `stops init` and `stops lift`, two stops between them by the writer `react` uses |
| `signed`, every floor | the release's gateway, run once on that plane: each stands at a document it read or signed |
| `signed`, the roster, route and policy bundle | the release's signers, called by its tests |
| `directory`, the pause file, stop list and route | the release's writers, called by the generator |
| `directory`, every floor | the same, with a made-up serial and digest: a placeholder no document has |

A restore under `signed` reads neither the pause file nor the stop list: an
operator puts them back. `upgrade024_test.go` does, and judges them for the
paths of the plane they were signed for.

In an export of the tag:

```sh
go build -o "$BIN/control" ./cmd/guardana-control
cp "$HERE/generate/directory_test.go" internal/recovery/upgrade_directory_test.go
cp "$HERE/generate/signed_test.go" cmd/guardana-gateway/upgrade_signed_unix_test.go
mkdir -m 700 /private/tmp/upgrade-0.24
TMPDIR=/private/tmp/upgrade-0.24 UPGRADE_BACKUPS="$OUT" CONTROL_BINARY="$BIN/control" \
  go test -run '^TestWriteUpgrade(Directory|Signed)Backup$' -count=1 ./internal/recovery ./cmd/guardana-gateway
rm -r /private/tmp/upgrade-0.24
```

A manifest's `source` and a signed body name where the plane stood. Neither
plane keeps a run, so no file holds the digest of a run's token. Every key here
is the public half of one that release's tests derive from a fixed seed; no
file holds a private key, a credential or a token.

A new run gives other times and directory names, which `upgrade024_test.go`
names.
