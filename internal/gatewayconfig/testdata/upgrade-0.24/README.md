# The configuration release 0.24.0 reads

`keys.jsonl` is every key of release 0.24.0 (tag `v0.24.0`), a line each, as
its own tables state it: the path, the kind of value and, for a key of a
closed set, each spelling. `N` stands for an index and `<name>` for a header.

`generate/main.go` prints the tables. In an export of the tag:

```sh
mkdir cmd/upgradekeys
cp "$HERE/generate/main.go" cmd/upgradekeys/
go run ./cmd/upgradekeys > keys.jsonl
```

`plane.yaml` is a whole configuration of that release, its
`cmd/guardana-gateway/testdata/doctor.yaml` byte for byte. The keys in it are
public halves.
