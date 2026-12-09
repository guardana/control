package policystate

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strconv"

	"github.com/guardana/control/internal/canon"
	"github.com/guardana/control/internal/files"
	"github.com/guardana/control/internal/policy"
	"github.com/guardana/control/internal/policy/strictjson"
)

// KindDetector is the floors an import of one outside detector's findings
// keeps for its tenant and project: the highest serial of the descriptor it
// admitted the detector under with that descriptor's digest, and the last
// batch sequence it accepted. Its directory holds that one floor, and only
// InitDetector, ReadDetector and RaiseDetector open it.
const KindDetector Kind = "detector"

// The vocabulary of a detector floor.
const (
	// ErrDetectorInvalid is a detector, tenant, project, serial, digest or
	// sequence no detector floor holds.
	ErrDetectorInvalid Error = "policystate: not a detector, tenant, project, serial, digest or sequence a detector floor holds"
	// ErrDetectorBelowFloor is a descriptor serial or a batch sequence
	// below the floor's.
	ErrDetectorBelowFloor Error = "policystate: the descriptor serial or the batch sequence is below the floor's"
	// ErrDetectorForked is the floor's descriptor serial with another
	// digest: two descriptors under one serial.
	ErrDetectorForked Error = "policystate: the descriptor serial is the floor's but its digest is another"
	// ErrDetectorScope is a detector floor kept for another detector,
	// tenant or project than the one asked for.
	ErrDetectorScope Error = "policystate: the detector floor is another detector's, tenant's or project's"
)

const (
	detectorMarkerFile = "detector.meta"
	detectorFloorFile  = "detector.floor.json"
)

var (
	detectorMarkerMembers = []string{"schema_version", "kind", "detector", "tenant", "project"}
	detectorFileMembers   = []string{"schema_version", "detector", "tenant", "project", "serial", "digest", "sequence"}
)

// DetectorScope is whose findings a detector floor counts.
type DetectorScope struct {
	Detector, Tenant, Project string
}

// DetectorFloor is a detector's floor: its scope, the descriptor serial with
// the digest of the descriptor at it, 0 and empty while it holds none, and
// the last batch sequence accepted, 0 before the first.
type DetectorFloor struct {
	DetectorScope
	Serial   int64
	Digest   string
	Sequence int64
}

// InitDetector makes dir the detector floor directory of scope, holding no
// serial and no sequence yet. It makes dir, mode 0700, when nothing stands
// at the name, and refuses as InitCheckpoint does: a floor made already with
// ErrExists, one whose file is gone with ErrFloorRemoved, another kind's
// directory with ErrWrongKind, and anything a crash does not leave with
// ErrForeignFile.
func InitDetector(ctx context.Context, dir string, scope DetectorScope) (err error) {
	body, err := encodeDetectorFile(DetectorFloor{DetectorScope: scope})
	if err != nil {
		return err
	}
	marker, err := encodeDetectorMarker(scope)
	if err != nil {
		return err
	}
	if err := makeDir(dir); err != nil {
		return err
	}
	d, err := openDir(dir)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, d.close()) }()
	unlock, err := d.lockToWrite(ctx)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, unlock()) }()
	entries, err := d.readDir()
	if err != nil {
		return fmt.Errorf("%w: %w", ErrNotStateDir, err)
	}
	if !onlyLeftovers(entries) {
		if _, err := d.judgeDetectorContents(entries); err != nil {
			return err
		}
		if holds(entries, detectorFloorFile) {
			return fmt.Errorf("%w: %s", ErrExists, detectorFloorFile)
		}
		return fmt.Errorf("%w: %s; a detector floor is made again only in a new directory", ErrFloorRemoved, detectorFloorFile)
	}
	if err := files.CreateNoReplaceIn(d.root, detectorMarkerFile, marker, 0o600); err != nil {
		return fmt.Errorf("%w: the marker: %w", ErrNotStateDir, err)
	}
	return files.CreateNoReplaceIn(d.root, detectorFloorFile, body, 0o600)
}

// ReadDetector reads the detector floor of scope from dir under the
// directory's lock and writes nothing. It refuses what RaiseDetector refuses
// before it compares, a directory kept for another scope with
// ErrDetectorScope among them.
func ReadDetector(ctx context.Context, dir string, scope DetectorScope) (_ DetectorFloor, err error) {
	if err := checkDetectorScope(scope); err != nil {
		return DetectorFloor{}, err
	}
	d, err := openDir(dir)
	if err != nil {
		return DetectorFloor{}, err
	}
	defer func() { err = errors.Join(err, d.close()) }()
	unlock, err := d.lock(ctx)
	if err != nil {
		return DetectorFloor{}, err
	}
	defer func() { err = errors.Join(err, unlock()) }()
	return d.readDetectorFloor(scope)
}

// ReadDetectorOf is ReadDetector of the scope the directory's marker names,
// for a reader that learns from the directory whose floor it keeps.
func ReadDetectorOf(ctx context.Context, dir string) (_ DetectorFloor, err error) {
	d, err := openDir(dir)
	if err != nil {
		return DetectorFloor{}, err
	}
	defer func() { err = errors.Join(err, d.close()) }()
	unlock, err := d.lock(ctx)
	if err != nil {
		return DetectorFloor{}, err
	}
	defer func() { err = errors.Join(err, unlock()) }()
	entries, err := d.readDir()
	if err != nil {
		return DetectorFloor{}, fmt.Errorf("%w: %w", ErrNotStateDir, err)
	}
	scope, err := d.judgeDetectorContents(entries)
	if err != nil {
		return DetectorFloor{}, err
	}
	return d.readDetectorFloor(scope)
}

// RaiseDetector holds the directory's exclusive lock while it reads the
// floor of next's scope and raises it to next: a descriptor serial below
// the floor's, or a batch sequence below it, is ErrDetectorBelowFloor, and
// the floor's serial with another digest ErrDetectorForked, each leaving
// the file as it was. A next equal to the floor leaves it as it was; any
// other replaces the file whole. It never creates a directory, a marker or
// a floor file, and waits for the lock until ctx ends. It returns the floor
// it leaves.
func RaiseDetector(ctx context.Context, dir string, next DetectorFloor) (_ DetectorFloor, err error) {
	if err := next.check(); err != nil {
		return DetectorFloor{}, err
	}
	if next.Serial == 0 || next.Sequence == 0 {
		return DetectorFloor{}, fmt.Errorf("%w: a raise names a descriptor serial and a batch sequence", ErrDetectorInvalid)
	}
	d, err := openDir(dir)
	if err != nil {
		return DetectorFloor{}, err
	}
	defer func() { err = errors.Join(err, d.close()) }()
	unlock, err := d.lockToWrite(ctx)
	if err != nil {
		return DetectorFloor{}, err
	}
	defer func() { err = errors.Join(err, unlock()) }()
	stored, err := d.readDetectorFloor(next.DetectorScope)
	if err != nil {
		return DetectorFloor{}, err
	}
	if err := raises(stored, next); err != nil {
		return DetectorFloor{}, err
	}
	if next == stored {
		return stored, nil
	}
	body, err := encodeDetectorFile(next)
	if err != nil {
		return DetectorFloor{}, err
	}
	if err := replaceIn(d.root, detectorFloorFile, body, 0o600); err != nil {
		return DetectorFloor{}, err
	}
	return next, nil
}

// raises refuses next as a raise of stored: a lower serial or sequence, or
// the stored serial with another digest.
func raises(stored, next DetectorFloor) error {
	switch {
	case next.Serial < stored.Serial:
		return fmt.Errorf("%w: serial %d, the floor's %d", ErrDetectorBelowFloor, next.Serial, stored.Serial)
	case next.Serial == stored.Serial && next.Digest != stored.Digest:
		return fmt.Errorf("%w: serial %d", ErrDetectorForked, next.Serial)
	case next.Sequence < stored.Sequence:
		return fmt.Errorf("%w: sequence %d, the floor's %d", ErrDetectorBelowFloor, next.Sequence, stored.Sequence)
	}
	return nil
}

func (d *dir) readDetectorFloor(scope DetectorScope) (DetectorFloor, error) {
	entries, err := d.readDir()
	if err != nil {
		return DetectorFloor{}, fmt.Errorf("%w: %w", ErrNotStateDir, err)
	}
	marked, err := d.judgeDetectorContents(entries)
	if err != nil {
		return DetectorFloor{}, err
	}
	if marked != scope {
		return DetectorFloor{}, ErrDetectorScope
	}
	raw, err := d.readFile(detectorFloorFile, maxFileBytes)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return DetectorFloor{}, fmt.Errorf("%w: %s", ErrNoFloor, detectorFloorFile)
	case err != nil:
		return DetectorFloor{}, err
	}
	f, err := decodeDetectorFile(raw)
	switch {
	case err != nil:
		return DetectorFloor{}, fmt.Errorf("%s: %w", detectorFloorFile, err)
	case f.DetectorScope != scope:
		return DetectorFloor{}, fmt.Errorf("%w: %s", ErrNameMismatch, detectorFloorFile)
	}
	return f, nil
}

// judgeDetectorContents refuses a directory holding another kind's marker,
// one holding no detector marker, and any name but the marker, the floor
// file and what a crash leaves. It returns the scope the marker names.
func (d *dir) judgeDetectorContents(entries []os.DirEntry) (DetectorScope, error) {
	for _, other := range []string{markerFile, routeMarkerFile, authorityMarkerFile, pauseMarkerFile, stopsMarkerFile, checkpointMarkerFile} {
		if holds(entries, other) {
			return DetectorScope{}, fmt.Errorf("%w: it holds another kind's floors, not a detector floor", ErrWrongKind)
		}
	}
	if !holds(entries, detectorMarkerFile) {
		return DetectorScope{}, fmt.Errorf("%w: it holds no %s", ErrNotStateDir, detectorMarkerFile)
	}
	raw, err := d.readFile(detectorMarkerFile, maxMarkerBytes)
	if err != nil {
		return DetectorScope{}, fmt.Errorf("%w: %w", ErrNotStateDir, err)
	}
	scope, err := decodeDetectorMarker(raw)
	if err != nil {
		return DetectorScope{}, fmt.Errorf("%w: the marker: %w", ErrNotStateDir, err)
	}
	if err := judgeEntries(entries, detectorMarkerFile, []string{detectorFloorFile}, func(name string) string { return name }); err != nil {
		return DetectorScope{}, err
	}
	return scope, nil
}

func checkDetectorScope(s DetectorScope) error {
	if !policy.ValidID(s.Detector) || !policy.ValidID(s.Tenant) || !policy.ValidID(s.Project) {
		return fmt.Errorf("%w: the detector, the tenant or the project", ErrDetectorInvalid)
	}
	return nil
}

func (f DetectorFloor) check() error {
	if err := checkDetectorScope(f.DetectorScope); err != nil {
		return err
	}
	switch {
	case f.Sequence < 0 || f.Sequence > policy.MaxSerial:
		return fmt.Errorf("%w: sequence %d", ErrDetectorInvalid, f.Sequence)
	case f.Serial == 0 && f.Digest == "":
		return nil
	case f.Serial < 1 || f.Serial > policy.MaxSerial:
		return fmt.Errorf("%w: serial %d", ErrDetectorInvalid, f.Serial)
	case !canon.ValidDigest(f.Digest):
		return fmt.Errorf("%w: the digest", ErrDetectorInvalid)
	}
	return nil
}

type detectorMarkerBody struct {
	SchemaVersion string `json:"schema_version"`
	Kind          Kind   `json:"kind"`
	Detector      string `json:"detector"`
	Tenant        string `json:"tenant"`
	Project       string `json:"project"`
}

type detectorFileBody struct {
	SchemaVersion string  `json:"schema_version"`
	Detector      string  `json:"detector"`
	Tenant        string  `json:"tenant"`
	Project       string  `json:"project"`
	Serial        *int64  `json:"serial"`
	Digest        *string `json:"digest"`
	Sequence      int64   `json:"sequence"`
}

func encodeDetectorMarker(s DetectorScope) ([]byte, error) {
	if err := checkDetectorScope(s); err != nil {
		return nil, err
	}
	body, err := encode(detectorMarkerBody{SchemaVersion: SchemaVersion, Kind: KindDetector, Detector: s.Detector, Tenant: s.Tenant, Project: s.Project})
	if err != nil {
		return nil, err
	}
	if back, err := decodeDetectorMarker(body); err != nil || back != s {
		return nil, errors.Join(ErrUnwritable, err)
	}
	return body, nil
}

func decodeDetectorMarker(raw []byte) (DetectorScope, error) {
	members, err := readObject(raw, detectorMarkerMembers)
	if err != nil {
		return DetectorScope{}, err
	}
	if _, err := canon.CanonicalizeJSON(raw); err != nil {
		return DetectorScope{}, fmt.Errorf("%w: not canonical JSON", ErrMalformed)
	}
	if err := checkSchemaVersion(members["schema_version"]); err != nil {
		return DetectorScope{}, err
	}
	if named, ok := strictjson.String(members["kind"]); !ok || Kind(named) != KindDetector {
		return DetectorScope{}, fmt.Errorf("%w: kind", ErrMalformed)
	}
	return readDetectorScope(members)
}

func readDetectorScope(members strictjson.Object) (DetectorScope, error) {
	detector, okD := strictjson.String(members["detector"])
	tenant, okT := strictjson.String(members["tenant"])
	project, okP := strictjson.String(members["project"])
	if !okD || !okT || !okP {
		return DetectorScope{}, fmt.Errorf("%w: detector, tenant or project is not a string", ErrMalformed)
	}
	s := DetectorScope{Detector: detector, Tenant: tenant, Project: project}
	if err := checkDetectorScope(s); err != nil {
		return DetectorScope{}, fmt.Errorf("%w: %w", ErrMalformed, err)
	}
	return s, nil
}

func encodeDetectorFile(f DetectorFloor) ([]byte, error) {
	if err := f.check(); err != nil {
		return nil, err
	}
	out := detectorFileBody{SchemaVersion: SchemaVersion, Detector: f.Detector, Tenant: f.Tenant, Project: f.Project, Sequence: f.Sequence}
	if f.Serial != 0 {
		out.Serial, out.Digest = &f.Serial, &f.Digest
	}
	body, err := encode(out)
	if err != nil {
		return nil, err
	}
	if back, err := decodeDetectorFile(body); err != nil || back != f {
		return nil, errors.Join(ErrUnwritable, err)
	}
	return body, nil
}

// decodeDetectorFile reads one detector floor file: serial and digest both
// null, or a serial and digest check takes, and a sequence from 0.
func decodeDetectorFile(raw []byte) (DetectorFloor, error) {
	members, err := readObject(raw, detectorFileMembers)
	if err != nil {
		return DetectorFloor{}, err
	}
	if _, err := canon.CanonicalizeJSON(raw); err != nil {
		return DetectorFloor{}, fmt.Errorf("%w: not canonical JSON", ErrMalformed)
	}
	if err := checkSchemaVersion(members["schema_version"]); err != nil {
		return DetectorFloor{}, err
	}
	scope, err := readDetectorScope(members)
	if err != nil {
		return DetectorFloor{}, err
	}
	f := DetectorFloor{DetectorScope: scope}
	if f.Sequence, err = strconv.ParseInt(string(members["sequence"]), 10, 64); err != nil {
		return DetectorFloor{}, fmt.Errorf("%w: sequence is not a sequence", ErrMalformed)
	}
	serial, digest := members["serial"], members["digest"]
	switch {
	case isNull(serial) != isNull(digest):
		return DetectorFloor{}, fmt.Errorf("%w: serial and digest are not both set or both null", ErrMalformed)
	case !isNull(serial):
		var ok bool
		if f.Serial, err = strconv.ParseInt(string(serial), 10, 64); err != nil || f.Serial == 0 {
			return DetectorFloor{}, fmt.Errorf("%w: serial is not a serial", ErrMalformed)
		}
		if f.Digest, ok = strictjson.String(digest); !ok {
			return DetectorFloor{}, fmt.Errorf("%w: digest is not a string", ErrMalformed)
		}
	}
	if err := f.check(); err != nil {
		return DetectorFloor{}, fmt.Errorf("%w: %w", ErrMalformed, err)
	}
	return f, nil
}
