# Conformance cases for the notifier port

`cases.json` holds the cases a sender and a receiver of
`notifier/v1alpha1` notices agree on: the notice line, the member a reader
refuses one over, the delivery key and notice id of each source, and the
signature a webhook post carries. Its `about` member states the shape of a
notice, how the notice id and the signature are computed, and the
receiver's window of 300 seconds either way of its clock.

`notify --format notice` hands a program these lines, and `notify
--webhook` posts them. Delivery is at least once: a receiver drops a notice
id it has seen. A held notice's `tool_name` and `principal` are read from
the hold's projection, which is not bound to its action digest.

To run it in another language, read every case, judge each notice line or
signed post with your code, compare with `want`, and fail on an unknown rule
and on any case you did not run.
`go test ./internal/notify/` runs it in Go.

## Checking a program

`program.json` lists what a service does with a program `notify` starts, and
the outcome wanted; its `about` member states each. From this repository:

```sh
go run scripts/check-notifier.go --service http --answer 200:ok -- \
    ./my-notifier --url-file {url_file} --ca-file {ca_file}
go run scripts/check-notifier.go --service smtp -- \
    ./my-notifier --server {server} --password-file {password_file} --ca-file {ca_file}
```

`--answer` is your service's answer to a message it took. The runner replaces
each placeholder and starts the program once per case against a stand-in on
`127.0.0.1`. A program that takes no address or root is not testable here.

The `signature` cases are counted as not a program's, never as passed. A
program killed at `--limit` counts as not having delivered; `--must-end` fails
it. A program sends a notice the service took once: a repeat fails.
`--must-send-once` also fails any other second message, one without the notice
id or one after a failure. A pass does not show that the real service takes the
message.
