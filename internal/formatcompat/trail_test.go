package formatcompat

import (
	"bytes"

	"github.com/guardana/control/internal/checkpointfile"
	"github.com/guardana/control/internal/coverage"
	"github.com/guardana/control/internal/evidence"
	"github.com/guardana/control/internal/segmentlog"
)

// fixtureLimit bounds what a reader that takes a count may read of a fixture.
const fixtureLimit = 1000

func trailFormats() map[string]format {
	return map[string]format{
		"Wire messages": {read: bytesOf(readEvents)},
		"Evidence export": {
			read: bytesOf(func(b []byte) error { _, err := coverage.ReadExport(bytes.NewReader(b)); return err }),
			also: map[string]func(string) error{"checkpointfile": bytesOf(func(b []byte) error {
				_, err := checkpointfile.ReadEvidenceExport(bytes.NewReader(b), fixtureLimit)
				return err
			})},
			versionFirst: exportRule(),
			member:       "version",
		},
		"Checkpoint export": {read: bytesOf(readCheckpointExport), versionFirst: exportRule()},
		"Checkpoint anchor": {
			read:         bytesOf(func(b []byte) error { _, err := checkpointfile.ReadAnchor(b); return err }),
			versionFirst: exportRule(),
		},
		"Segment manifest": {
			read: func(dir string) error { return segmentlog.JudgeDir(dir, 1<<16) },
			versionFirst: &versionRule{
				member:    "version",
				refusal:   segmentlog.ErrVersion,
				identity:  formatNamed(),
				noVersion: map[string]string{segmentlog.LockName: "a writer locks the file and writes nothing in it"},
			},
		},
		"Checkpoint envelope": {
			read: bytesOf(func(b []byte) error {
				_, err := checkpointfile.ParseEnvelope(bytes.TrimSuffix(b, []byte("\n")))
				return err
			}),
		},
	}
}

// formatNamed is the identity of a format whose files name it.
func formatNamed() map[string]string {
	return map[string]string{"format": "a version is this format's only in a file that names the format"}
}

// exportRule is the rule of the exports and the anchor, whose readers wrap
// one error for every refusal and none for a version alone.
func exportRule() *versionRule {
	return &versionRule{member: "version", says: "version 9.3: major 9 is not one this reader reads", identity: formatNamed()}
}

// readEvents reads evidence lines as a trail's reader does: each line an
// event, and each event of a version this build reads.
func readEvents(b []byte) error {
	events, err := evidence.DecodeJSONL(bytes.NewReader(b), fixtureLimit)
	if err != nil {
		return err
	}
	for _, ev := range events {
		if err := evidence.CheckEventVersion(ev); err != nil {
			return err
		}
	}
	return nil
}

func readCheckpointExport(b []byte) error {
	_, _, _, err := checkpointfile.ReadExport(bytes.NewReader(b), fixtureLimit)
	return err
}
