package verify

// Result is whether the export shows both calls through the plane, with the
// client's file still leading there.
type Result string

// The results.
const (
	Shown    Result = "shown"
	NotShown Result = "not-shown"
)

// FileState is what the client's file is against the one the plan leaves.
type FileState string

// The states of the file. One that is gone, or that is a link, is changed.
const (
	FileAsApplied FileState = "as-applied"
	FileChanged   FileState = "changed"
	FileNotRead   FileState = "not-read"
)

// TimeOf is whose time the calls of a report are counted from. Its String is
// the time in words.
type TimeOf string

// The latest of three times: the backup's, which is the first apply's, the
// client's file's, which the apply in force made anew, and that of the plane's
// configuration, which was another one until then for all that is known.
const (
	TimeOfBackup TimeOf = "backup"
	TimeOfFile   TimeOf = "client-file"
	TimeOfPlane  TimeOf = "plane-config"
	// TimeOfBackupAlone is the backup's where the client's file has no time to
	// know, as one that is gone or is another entry than a file, and the
	// configuration's is no later. Nothing is shown then.
	TimeOfBackupAlone TimeOf = "backup-alone"
)

// State is how far a call got.
type State string

// The states of a call.
const (
	// StateRan is a call that started and completed.
	StateRan State = "ran"
	// StateFailed is one that started and whose end is a failure.
	StateFailed State = "failed"
	// StateUncertain is one that started, and may or may not have taken effect.
	StateUncertain State = "uncertain"
	StateRefused   State = "refused"
	// StateWaiting is one held for an approval nobody has given or refused.
	StateWaiting State = "waiting"
	// StateUnfinished is one that never started and was not refused either.
	StateUnfinished State = "unfinished"
	// StateBroken is a chain that is no coherent account of one request, and
	// StateIndeterminate one this build cannot read either way.
	StateBroken        State = "broken"
	StateIndeterminate State = "indeterminate"
)

var states = []State{
	StateRan, StateFailed, StateUncertain, StateRefused, StateWaiting, StateUnfinished, StateBroken, StateIndeterminate,
}

// Shows is what a chain counts as.
type Shows string

// What a chain counts as. A call that was held and then ran counts as held.
const (
	ShowsAllowed Shows = "allowed"
	ShowsStopped Shows = "refused-or-held"
)

// Reason is why a chain counts as nothing. Its String is the sentence.
type Reason string

// The reasons.
const (
	ReasonBroken        Reason = "chain-broken"
	ReasonIndeterminate Reason = "chain-indeterminate"
	ReasonUnclassified  Reason = "unclassified"
	ReasonNotEnforced   Reason = "not-enforced"
	ReasonUncertain     Reason = "uncertain"
	ReasonRead          Reason = "a-read"
	ReasonNotRun        Reason = "did-not-complete"
	ReasonNotAllow      Reason = "verdict-not-allow"
)

// Missing is why the result is not shown. Its String is the sentence, with
// what to do next.
type Missing string

// What may be missing, in the order it is listed in.
const (
	MissingAllowed       Missing = "no-allowed-call"
	MissingStopped       Missing = "no-refused-or-held-call"
	MissingFileChanged   Missing = "file-changed"
	MissingFileNotRead   Missing = "file-not-read"
	MissingShadowed      Missing = "shadowed"
	MissingShadowUnknown Missing = "shadow-unknown"
	// MissingPlaneChanged is a plane's configuration that is not, byte for byte,
	// the one the plan was made from. What a change of it means is not judged.
	MissingPlaneChanged Missing = "plane-config-changed"
)

// Next is what to do about one call. Its String is the sentence.
type Next string

// The next steps.
const (
	NextApprovals Next = "list-approvals"
	NextRules     Next = "read-rule-ids"
	NextServer    Next = "check-the-server"
)

// GapCode is something the report cannot say. Its String is the sentence.
type GapCode string

// The gaps. Neither changes the result.
const (
	// GapExportNotVerified stands in every report: the export was read and not
	// checked.
	GapExportNotVerified GapCode = "export-not-verified"
	// GapExportNotWhole is an export that does not hold every line of its file.
	GapExportNotWhole GapCode = "export-not-whole"
)

// The steps back to a plan in force, from any state of the client's file.
const (
	byHand = "by hand, a regular file that holds the server's entry as the backup holds it"
	anew   = "plan again, apply the new plan, make the calls again, export the evidence again, and verify with the new plan."
)

var sentences = map[any]string{
	TimeOfBackup:      "the time of the backup",
	TimeOfFile:        "the time of the client's file as it stands",
	TimeOfPlane:       "the time of the plane's configuration file as it stands",
	TimeOfBackupAlone: "the time of the backup, since the client's file has none that is known",

	ReasonBroken:        "The events are no coherent account of one request.",
	ReasonIndeterminate: "The events hold a kind, a mode or a version this build does not read.",
	ReasonUnclassified:  "Nobody classified the tool, so its effect is not known.",
	ReasonNotEnforced:   "The plane decided the call in a mode that blocks none.",
	ReasonUncertain:     "It is not on record whether the call took effect.",
	ReasonRead:          "The call changes nothing, so its refusal does not show one that would.",
	ReasonNotRun:        "The call did not complete.",
	ReasonNotAllow:      "The policy's verdict is not ALLOW alone.",

	MissingAllowed: "No allowed call is shown. Make one from the client, and export the evidence again.",
	MissingStopped: "No refused or held call that would change something is shown. Make one from the client, and export the evidence again.",
	MissingFileChanged: "The client's file is not as the plan leaves it, so the client may not call through the plane now. " +
		"Make it, " + byHand + ", then " + anew,
	MissingFileNotRead:   "The client's file could not be read, so it is not known where the client's calls go. Make it readable, and verify again.",
	MissingShadowed:      "The client reads a server of the same name from another file first. Take that one out, and verify again.",
	MissingShadowUnknown: "It is not known whether the client reads the server from another file first. See to the causes the shadow names, and verify again.",
	MissingPlaneChanged: "The plane's configuration is not the file the plan was made from, so the calls may be another plane's, another server's or not enforced. " +
		"Undo the plan or, where undo refuses, make the client's file, " + byHand + ". Then " + anew,

	NextApprovals: "The call waits for an approval: list the plane's with `approvals list`.",
	NextRules:     "Read the rule ids and the codes of the decision.",
	NextServer:    "The call may have taken effect. Check the server, and never retry the call blindly.",

	GapExportNotVerified: "This command did not check the export's digests, the links between its events or its signatures, and ran no command that does.",
	GapExportNotWhole:    "The export does not hold every line of its file, so a call that is not listed may have been made.",
}

// String is the time in words.
func (o TimeOf) String() string { return sentences[o] }

// String is the reason as a sentence.
func (r Reason) String() string { return sentences[r] }

// NeedsBackup reports whether the sentence sends the reader to the backup.
func (m Missing) NeedsBackup() bool { return m == MissingFileChanged || m == MissingPlaneChanged }

// String is what is missing as a sentence, with what to do next.
func (m Missing) String() string { return sentences[m] }

// String is the next step as a sentence.
func (n Next) String() string { return sentences[n] }

// String is the gap as a sentence.
func (g GapCode) String() string { return sentences[g] }
