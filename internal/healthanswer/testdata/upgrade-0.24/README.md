# Health answers release 0.24.0 wrote

Each `*.json` is the body a plane of release 0.24.0 (tag `v0.24.0`) answered,
byte for byte. `-counted` is the handler of `GET /healthz`, `-whole` that of
`health.socket`.

| File | The plane |
|---|---|
| `stopped` | opened runs, two pauses, two stops in force and one it does not hold |
| `signed-stops` | a signed stop list and a signed route |
| `signed-pause` | a signed pause |
| `signed-runs` | signed runs, a close in doubt under a roster below its floor |
| `enforce` | the enforcement API, one execution open and one call denied |
| `halted` | halted on arguments that were not authorized, its spool closed and its exporter stopped by that |
| `checkpoints` | two checkpoints shipped, one it could raise no floor to, and four it could not keep |
| `unread` | the plane of `stopped` once neither its pause file nor its stop list can be read |

Between them they carry every member 0.24.0 writes that this build reads;
`upgrade024_test.go` names the ones a later release added.

`generate/health_test.go` builds the planes and asks their handlers. In an
export of the tag:

```sh
cp "$HERE/generate/health_test.go" cmd/guardana-gateway/upgrade_health_unix_test.go
mkdir "$OUT/health"
UPGRADE_HEALTH="$OUT/health" \
  go test -run '^TestWriteUpgradeHealthAnswers$' -count=1 ./cmd/guardana-gateway
```

The key ids are of keys that release's tests derive from fixed seeds; no
answer holds a key.
