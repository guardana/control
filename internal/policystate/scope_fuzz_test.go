package policystate

import (
	"bytes"
	"reflect"
	"testing"

	"github.com/guardana/control/internal/formatseeds"
)

// The floors of one tenant and project: the pause, stop list, detector and
// checkpoint floors. Each target holds one decoder to the floor file's
// properties: no panic, and whatever it accepts writes back as bytes it
// reads back the same.

func FuzzPauseFile(f *testing.F) {
	f.Add([]byte(`{"schema_version":"1.0","tenant":"acme","project":"orders","serial":null,"digest":null}`))
	for _, b := range formatseeds.Files(f, "floor-directories", "*/pause/pause.floor.json") {
		f.Add(b)
	}
	f.Fuzz(func(t *testing.T, raw []byte) { writesBack(t, raw, decodePauseFile, encodePauseFile) })
}

func FuzzPauseMarker(f *testing.F) {
	for _, b := range formatseeds.Files(f, "floor-directories", "*/pause/pause.meta") {
		f.Add(b)
	}
	f.Fuzz(func(t *testing.T, raw []byte) {
		writesBack(t, raw, scopeFrom(decodePauseMarker), scopeTo(encodePauseMarker))
	})
}

func FuzzStopsFile(f *testing.F) {
	f.Add([]byte(`{"schema_version":"1.0","tenant":"acme","project":"orders","serial":null,"digest":null,"length":null,"prefix":null}`))
	for _, b := range formatseeds.Files(f, "floor-directories", "*/stops/stops.floor.json") {
		f.Add(b)
	}
	f.Fuzz(func(t *testing.T, raw []byte) { writesBack(t, raw, decodeStopsFile, encodeStopsFile) })
}

func FuzzStopsMarker(f *testing.F) {
	for _, b := range formatseeds.Files(f, "floor-directories", "*/stops/stops.meta") {
		f.Add(b)
	}
	f.Fuzz(func(t *testing.T, raw []byte) {
		writesBack(t, raw, scopeFrom(decodeStopsMarker), scopeTo(encodeStopsMarker))
	})
}

// detectorFile is a detector floor file as its decoder reads it.
type detectorFile struct {
	floor DetectorFloor
	note  *DetectorReset
}

func FuzzDetectorFile(f *testing.F) {
	const unreset = `{"schema_version":"1.0","detector":"d","tenant":"acme","project":"orders","serial":null,"digest":null,"sequence":0,`
	f.Add([]byte(unreset + `"reset_reason":null,"reset_from":null}`))
	f.Add([]byte(unreset + `"reset_reason":"the file was lost","reset_from":null}`))
	for _, b := range formatseeds.Files(f, "floor-directories", "*/detector/detector.floor.json") {
		f.Add(b)
	}
	f.Fuzz(func(t *testing.T, raw []byte) {
		writesBack(t, raw, func(raw []byte) (detectorFile, error) {
			floor, note, err := decodeDetectorFile(raw)
			return detectorFile{floor, note}, err
		}, func(d detectorFile) ([]byte, error) { return encodeDetectorFile(d.floor, d.note) })
	})
}

func FuzzDetectorMarker(f *testing.F) {
	for _, b := range formatseeds.Files(f, "floor-directories", "*/detector/detector.meta") {
		f.Add(b)
	}
	f.Fuzz(func(t *testing.T, raw []byte) { writesBack(t, raw, decodeDetectorMarker, encodeDetectorMarker) })
}

func FuzzCheckpointFile(f *testing.F) {
	f.Add([]byte(`{"schema_version":"1.0","plane":"plane-a","tenant":"acme","project":"orders","serial":null,"digest":null}`))
	for _, b := range formatseeds.Files(f, "floor-directories", "*/checkpoint/checkpoint.floor.json") {
		f.Add(b)
	}
	f.Fuzz(func(t *testing.T, raw []byte) { writesBack(t, raw, decodeCheckpointFile, encodeCheckpointFile) })
}

func FuzzCheckpointMarker(f *testing.F) {
	for _, b := range formatseeds.Files(f, "floor-directories", "*/checkpoint/checkpoint.meta") {
		f.Add(b)
	}
	f.Fuzz(func(t *testing.T, raw []byte) { writesBack(t, raw, decodeCheckpointMarker, encodeCheckpointMarker) })
}

// scopeFrom and scopeTo are a marker's decoder and encoder over its tenant
// and project as one value.
func scopeFrom(decode func([]byte) (string, string, error)) func([]byte) ([2]string, error) {
	return func(raw []byte) ([2]string, error) {
		tenant, project, err := decode(raw)
		return [2]string{tenant, project}, err
	}
}

func scopeTo(encode func(string, string) ([]byte, error)) func([2]string) ([]byte, error) {
	return func(s [2]string) ([]byte, error) { return encode(s[0], s[1]) }
}

// writesBack holds raw, where decode accepts it, to being written by encode
// as bytes that decode to the same value and are written again the same.
func writesBack[T any](t *testing.T, raw []byte, decode func([]byte) (T, error), encode func(T) ([]byte, error)) {
	t.Helper()
	got, err := decode(raw)
	if err != nil {
		return
	}
	written, err := encode(got)
	if err != nil {
		t.Fatalf("the writer refused what the reader accepted: %v\n%s", err, raw)
	}
	back, err := decode(written)
	if err != nil || !reflect.DeepEqual(back, got) {
		t.Fatalf("read back as %+v, %v\nfrom %s\nwritten from %s", back, err, written, raw)
	}
	if again, err := encode(back); err != nil || !bytes.Equal(again, written) {
		t.Fatalf("written twice as\n%s\n%s", written, again)
	}
}
