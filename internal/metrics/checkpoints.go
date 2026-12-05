package metrics

import (
	"slices"
	"strconv"

	"github.com/guardana/control/internal/checkpointer"
)

// CheckpointReading is what the plane's checkpoint signer and exporter
// counted (ADR-0096); all zero where no checkpoint key is configured.
type CheckpointReading struct {
	// On says a checkpoint key is configured.
	On bool
	// Unknown holds 1 under each cause the integrity of the checkpoints is
	// unknown for, and nothing while it is known.
	Unknown map[checkpointer.Cause]uint64
	Signer  checkpointer.Stats
	Export  CheckpointExport
}

// CheckpointExport is what the checkpoint exporter counted.
type CheckpointExport struct {
	Accepted, Quarantined, Refused uint64
}

// checkpointCauses are the causes an unknown integrity names.
var checkpointCauses = []checkpointer.Cause{
	checkpointer.CauseKey, checkpointer.CauseFloor, checkpointer.CauseSign, checkpointer.CauseAppend, checkpointer.CauseCollector,
	checkpointer.CauseTrust,
}

// checkpointRows are the checkpoint signer's and its exporter's.
var checkpointRows = []Metric{
	flag("checkpoint_signing", "Checkpoints.On",
		"1 when a checkpoint key is configured, so the plane signs checkpoints over its trail.",
		func(r Reading) bool { return r.Checkpoints.On }),
	labelled(Gauge, "checkpoint_integrity_unknown", "cause", "Checkpoints.Unknown",
		"1 under each cause the integrity of the plane's checkpoints is unknown for; no sample while it is known. "+
			"A cause outside the signer's list is counted under "+Other+".",
		func(r Reading) ([]sample, error) {
			return closedSamples(r.Checkpoints.Unknown, func(c checkpointer.Cause) bool { return slices.Contains(checkpointCauses, c) })
		}),
	count("checkpoints_kept_total", "Checkpoints.Signer.Kept",
		"Checkpoints signed and kept in the checkpoint log.",
		func(r Reading) uint64 { return r.Checkpoints.Signer.Kept }),
	count("checkpoint_sign_failures_total", "Checkpoints.Signer.SignFailures",
		"Checkpoints that could not be signed; their seals go into the next.",
		func(r Reading) uint64 { return r.Checkpoints.Signer.SignFailures }),
	count("checkpoint_append_failures_total", "Checkpoints.Signer.AppendFailures",
		"Signed checkpoints the checkpoint log did not keep; their seals go into the next.",
		func(r Reading) uint64 { return r.Checkpoints.Signer.AppendFailures }),
	count("checkpoint_floor_failures_total", "Checkpoints.Signer.FloorFailures",
		"Kept checkpoints the checkpoint floor could not be raised to.",
		func(r Reading) uint64 { return r.Checkpoints.Signer.FloorFailures }),
	{
		Name: Prefix() + "checkpoint_sequence", Type: Gauge, Reads: "Checkpoints.Signer.Sequence",
		Help: "Sequence of the last checkpoint kept, or of the floor the signer went on from.",
		read: func(r Reading) ([]sample, error) {
			return one(strconv.FormatUint(r.Checkpoints.Signer.Sequence, 10)), nil
		},
	},
	count("checkpoint_exporter_accepted_total", "Checkpoints.Export.Accepted",
		"Checkpoints a collector accepted.",
		func(r Reading) uint64 { return r.Checkpoints.Export.Accepted }),
	count("checkpoint_exporter_quarantined_total", "Checkpoints.Export.Quarantined",
		"Checkpoints the exporter passed over after a collector refused them three times running or dropped them; "+
			"they stay in the plane's checkpoint log.",
		func(r Reading) uint64 { return r.Checkpoints.Export.Quarantined }),
	count("checkpoint_exporter_refused_total", "Checkpoints.Export.Refused",
		"Answers 400, 413 and 422 to requests of checkpoints.",
		func(r Reading) uint64 { return r.Checkpoints.Export.Refused }),
}
