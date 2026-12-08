# Conformance cases for the sensor port

`cases.json` holds the cases an importer of kind `observation-records` passes:
a source descriptor, an arrival time and the input lines of one import, and
either the member a descriptor refusal names or the records the import
yields. Its `about` member states how to build the input, how to compare the
records and in which order a refused line's reasons are tried. A sensor
reads the same cases for the lines it writes: a kept line is one the
importer takes, with the id the sensor must derive.

To run it in another language, read every case, import its input with your
importer, compare each record with `want.records` as a JSON value, and fail
on a rule you do not know and on any case you did not run.
`go test ./internal/ingest/obsrecords/` runs it in Go.
