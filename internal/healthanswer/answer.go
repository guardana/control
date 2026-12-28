package healthanswer

// Schema is the one schema this build writes and reads. It is a major with no
// minors: once the format is stable, a member added, removed or changed in
// meaning takes the next number.
const Schema = "3"

// Answer is a health answer of Schema. A nil member is one the answer does not
// carry, and an object it does not carry has only nil members, so an absent
// counter is never read as zero: an earlier release wrote this schema with
// fewer members, a plane leaves out what it has not configured, and only the
// health socket names runs, stops and signers.
type Answer struct {
	Schema      string      `json:"schema"`
	Status      *string     `json:"status"`
	Mode        *string     `json:"mode"`
	Adapter     *string     `json:"adapter"`
	UptimeS     *float64    `json:"uptime_seconds"`
	Halted      *bool       `json:"halted"`
	Halt        Halt        `json:"halt"`
	Bundle      Bundle      `json:"bundle"`
	Policy      Policy      `json:"policy"`
	Pipeline    Pipeline    `json:"pipeline"`
	Approvals   Approvals   `json:"approvals"`
	Trust       Trust       `json:"trust"`
	Operators   Operators   `json:"operators"`
	Runs        Runs        `json:"runs"`
	Enforce     Enforce     `json:"enforce"`
	Spool       Spool       `json:"spool"`
	Exporter    Exporter    `json:"exporter"`
	Checkpoints Checkpoints `json:"checkpoints"`
	Pause       Pause       `json:"pause"`
	Stops       Stops       `json:"stops"`
	Listener    Listener    `json:"listener"`
	Problems    []string    `json:"problems"`
}

// Halt is what halted the plane.
type Halt struct {
	ExecutedArgsMismatch *bool `json:"executed_args_mismatch"`
	EvidenceUnwritable   *bool `json:"evidence_unwritable"`
}

// Bundle is the policy bundle the plane serves.
type Bundle struct {
	ID          *string `json:"id"`
	Version     *string `json:"version"`
	Digest      *string `json:"digest"`
	Serial      *int64  `json:"serial"`
	ConfirmedAt *string `json:"confirmed_at"`
}

// Policy is how the bundle stands against its freshness statement.
type Policy struct {
	Freshness        *string `json:"freshness"`
	ConfirmedAt      *string `json:"confirmed_at"`
	ExpiresAt        *string `json:"expires_at"`
	SecondsLeft      *int64  `json:"seconds_left"`
	SecondsSincePoll *int64  `json:"seconds_since_poll"`
	Refresh          Refresh `json:"refresh"`
}

// Refresh is what the policy refresher counted, its refusals by cause.
type Refresh struct {
	Refused           map[string]uint64 `json:"refused"`
	AwaitingStatement *uint64           `json:"awaiting_statement"`
	AwaitingBundle    *uint64           `json:"awaiting_bundle"`
	Withdrawals       *uint64           `json:"withdrawals"`
}

// Pipeline is what the pipeline counted, and an MCP adapter beside it. Blocks
// is by reason code.
type Pipeline struct {
	Blocks                   map[string]uint64 `json:"blocks"`
	Pending                  *uint64           `json:"pending"`
	Executed                 *uint64           `json:"executed"`
	SinkFailuresBeforeEffect *uint64           `json:"sink_failures_before_effect"`
	SinkFailuresAfterEffect  *uint64           `json:"sink_failures_after_effect"`
	SinkFailuresAbandoned    *uint64           `json:"sink_failures_abandoned"`
	SealFailures             *uint64           `json:"seal_failures"`
	SealFailuresAfterEffect  *uint64           `json:"seal_failures_after_effect"`
	SealFailuresAbandoned    *uint64           `json:"seal_failures_abandoned"`
	ReadsUnrecorded          *uint64           `json:"reads_unrecorded"`
	Mismatches               *uint64           `json:"mismatches"`
	MultiUseRefused          *uint64           `json:"multi_use_refused"`
	StaleHandedOut           *uint64           `json:"stale_handed_out"`
	Open                     *uint64           `json:"open"`
	Held                     *uint64           `json:"held"`
	Abandoned                *uint64           `json:"abandoned"`
	RunsHalted               *uint64           `json:"runs_halted"`
	Runs                     *uint64           `json:"runs"`
	FlowUncomputed           *uint64           `json:"flow_uncomputed"`
	Admitted                 *uint64           `json:"admitted"`
	Blocked                  *uint64           `json:"blocked"`
	Sent                     *uint64           `json:"sent"`
	CloseFailures            *uint64           `json:"close_failures"`
	RefreshFailures          *uint64           `json:"refresh_failures"`
	Asks                     Asks              `json:"asks"`
}

// Asks is what the plane asked the external decision point.
type Asks struct {
	Made              *uint64 `json:"made"`
	Allowed           *uint64 `json:"allowed"`
	Denied            *uint64 `json:"denied"`
	DeniedObligations *uint64 `json:"denied_obligations"`
	TimedOut          *uint64 `json:"timed_out"`
	Unavailable       *uint64 `json:"unavailable"`
	AnswerRefused     *uint64 `json:"answer_refused"`
	WaitUS            *uint64 `json:"wait_us"`
	WithoutRequestID  *uint64 `json:"without_request_id"`
}

// Approvals is where a held request is kept and what became of the holds.
type Approvals struct {
	Authority           Authority `json:"authority"`
	HoldJournal         *bool     `json:"hold_journal"`
	ReconcileIncomplete *bool     `json:"reconcile_incomplete"`
	HoldsClosed         *uint64   `json:"holds_closed"`
	HoldsUnmeasured     *uint64   `json:"holds_unmeasured"`
	UnheldRecords       *uint64   `json:"unheld_records"`
	JournalRefusals     *uint64   `json:"journal_refusals"`
	HeldTrailsLeftOpen  *uint64   `json:"held_trails_left_open"`
	HoldsForeign        *uint64   `json:"holds_foreign"`
	GiveUpsUnconfirmed  *uint64   `json:"give_ups_unconfirmed"`
	Limits              []string  `json:"limits"`
	Sweep               Sweep     `json:"sweep"`
}

// Authority is the approval authority, its counts and refusals by cause.
type Authority struct {
	Kind         *string           `json:"kind"`
	State        *string           `json:"state"`
	Refused      map[string]uint64 `json:"refused"`
	Counts       map[string]uint64 `json:"counts"`
	Limits       []string          `json:"limits"`
	InboxEntries *uint64           `json:"inbox_entries"`
	InboxFull    *bool             `json:"inbox_full"`
}

// Sweep is what the sweeps of the approval stores forgot and could not.
type Sweep struct {
	RecordsForgotten *uint64 `json:"records_forgotten"`
	RecordsFailed    *uint64 `json:"records_failed"`
	MarksForgotten   *uint64 `json:"marks_forgotten"`
	MarksFailed      *uint64 `json:"marks_failed"`
	AnswersForgotten *uint64 `json:"answers_forgotten"`
	AnswersFailed    *uint64 `json:"answers_failed"`
	AnswersRefused   *uint64 `json:"answers_refused"`
}

// Trust is the trust roster the signed authority judges answers with.
type Trust struct {
	Kind     *string           `json:"kind"`
	State    *string           `json:"state"`
	PlaneID  *string           `json:"plane_id"`
	RosterID *string           `json:"roster_id"`
	Serial   *int64            `json:"serial"`
	Last     *string           `json:"last"`
	Counts   map[string]uint64 `json:"counts"`
}

// Operators is the two operator ports.
type Operators struct {
	Authenticator Port `json:"authenticator"`
	Authorizer    Port `json:"authorizer"`
}

// Port is one operator port, its counts by cause.
type Port struct {
	Kind   *string           `json:"kind"`
	State  *string           `json:"state"`
	Counts map[string]uint64 `json:"counts"`
}

// Runs is where the plane's runs come from and what it refused, by cause.
type Runs struct {
	Kind             *string           `json:"kind"`
	Kept             *uint64           `json:"kept"`
	RefusedAtRequest map[string]uint64 `json:"refused_at_request"`
	RefusedAtMessage map[string]uint64 `json:"refused_at_message"`
	StateFailures    *uint64           `json:"state_failures"`
	Signed           RunsSigned        `json:"signed"`
}

// RunsSigned is what a signed runs directory counted of the records it judged
// and the closes it holds.
type RunsSigned struct {
	Judged                 *uint64 `json:"judged"`
	ClosesCarried          *uint64 `json:"closes_carried"`
	CarryFailed            *uint64 `json:"carry_failed"`
	ClosesInDoubt          *uint64 `json:"closes_in_doubt"`
	ClosesInDoubtNow       *uint64 `json:"closes_in_doubt_now"`
	ClosesSignerUnknownNow *uint64 `json:"closes_signer_unknown_now"`
	RefusedUnsigned        *uint64 `json:"refused_unsigned"`
	RefusedMalformed       *uint64 `json:"refused_malformed"`
	RefusedOtherDirectory  *uint64 `json:"refused_other_directory"`
	RefusedUnauthenticated *uint64 `json:"refused_unauthenticated"`
	RefusedOtherScope      *uint64 `json:"refused_other_scope"`
	RefusedUnauthorized    *uint64 `json:"refused_unauthorized"`
	RefusedAuthority       *uint64 `json:"refused_authority"`
	RefusedUnjudged        *uint64 `json:"refused_unjudged"`
	RefusedReplayed        *uint64 `json:"refused_replayed"`
	RefusedCloseInDoubt    *uint64 `json:"refused_close_in_doubt"`
	RefusedParentClosed    *uint64 `json:"refused_parent_closed"`
	RefusedPlaneOwned      *uint64 `json:"refused_plane_owned"`
	RefusedUnreadable      *uint64 `json:"refused_unreadable"`
}

// Enforce is what an enforcement API listener counted, its refusals by the
// contract's error code.
type Enforce struct {
	OpenHandles   *uint64           `json:"open_handles"`
	Executed      *uint64           `json:"executed"`
	Blocked       *uint64           `json:"blocked"`
	Pending       *uint64           `json:"pending"`
	Completed     *uint64           `json:"completed"`
	Aborted       *uint64           `json:"aborted"`
	Abandoned     *uint64           `json:"abandoned"`
	RecordsFailed *uint64           `json:"records_failed"`
	Refused       map[string]uint64 `json:"refused"`
}

// Spool is the evidence spool. An answer whose spool cannot report carries
// null in its place.
type Spool struct {
	Segments           *uint64 `json:"segments"`
	Bytes              *uint64 `json:"bytes"`
	Unacknowledged     *uint64 `json:"unacknowledged"`
	Reserved           *uint64 `json:"reserved"`
	OpenTrails         *uint64 `json:"open_trails"`
	QuarantinedRecords *uint64 `json:"quarantined_records"`
	QuarantinedBytes   *uint64 `json:"quarantined_bytes"`
	Truncated          *uint64 `json:"truncated"`
	OldestSegment      *uint64 `json:"oldest_segment"`
	OldestOffset       *uint64 `json:"oldest_offset"`
}

// Exporter is what the evidence exporter counted, its retries by cause.
type Exporter struct {
	Acknowledged     *uint64 `json:"acknowledged"`
	Quarantined      *uint64 `json:"quarantined"`
	PartialRejected  *uint64 `json:"partial_rejected"`
	Refused          *uint64 `json:"refused"`
	Retries          *uint64 `json:"retries"`
	RetriedTransport *uint64 `json:"retried_transport"`
	RetriedPeer      *uint64 `json:"retried_peer"`
	RetriedRedirect  *uint64 `json:"retried_redirect"`
	RetriedAuth      *uint64 `json:"retried_auth"`
	RetriedThrottled *uint64 `json:"retried_throttled"`
	RetriedServer    *uint64 `json:"retried_server"`
	RetriedAnswer    *uint64 `json:"retried_answer"`
	RetriedStatus    *uint64 `json:"retried_status"`
	Stopped          *string `json:"stopped"`
}

// Checkpoints is whether the integrity of the trail's checkpoints is known.
type Checkpoints struct {
	Integrity         *string  `json:"integrity"`
	Causes            []string `json:"causes"`
	Sequence          *uint64  `json:"sequence"`
	Kept              *uint64  `json:"kept"`
	SignFailures      *uint64  `json:"sign_failures"`
	AppendFailures    *uint64  `json:"append_failures"`
	FloorFailures     *uint64  `json:"floor_failures"`
	Exported          *uint64  `json:"exported"`
	ExportQuarantined *uint64  `json:"export_quarantined"`
	ExportRefused     *uint64  `json:"export_refused"`
}

// Pause is the operator's pause state; Coverage and CoverageCauses are by
// entry id.
type Pause struct {
	State          *string           `json:"state"`
	Cause          *string           `json:"cause"`
	Entries        *int              `json:"entries"`
	Global         *bool             `json:"global"`
	UnlistedOnly   []string          `json:"unlisted_only"`
	Coverage       map[string]string `json:"coverage"`
	CoverageCauses map[string]string `json:"coverage_causes"`
	AgeMS          *int64            `json:"age_ms"`
	Polls          PausePolls        `json:"polls"`
	Signed         PauseSigned       `json:"signed"`
}

// PausePolls is what the pause file's reader counted, its failures by cause.
type PausePolls struct {
	Made    *int64            `json:"made"`
	Failed  map[string]uint64 `json:"failed"`
	Changes *uint64           `json:"changes"`
}

// PauseSigned is the signed pause document in force.
type PauseSigned struct {
	Subject *string `json:"subject"`
	KeyID   *string `json:"key_id"`
	Serial  *int64  `json:"serial"`
	Floor   *int64  `json:"floor"`
}

// Stops is the stop state.
type Stops struct {
	State         *string     `json:"state"`
	Cause         *string     `json:"cause"`
	Route         Route       `json:"route"`
	Floor         *string     `json:"floor"`
	ListID        *string     `json:"list_id"`
	AgeMS         *int64      `json:"age_ms"`
	Active        *uint64     `json:"active"`
	Entries       []Stop      `json:"entries"`
	Usage         Usage       `json:"usage"`
	Degraded      *bool       `json:"degraded"`
	Unheld        *uint64     `json:"unheld"`
	Unread        *uint64     `json:"unread"`
	UnheldEntries []string    `json:"unheld_entries"`
	UnreadEntries []string    `json:"unread_entries"`
	Polls         StopPolls   `json:"polls"`
	Signed        StopsSigned `json:"signed"`
}

// Route is the reaction route the stops arrive by.
type Route struct {
	ID     *string `json:"id"`
	Serial *int64  `json:"serial"`
	Digest *string `json:"digest"`
}

// Stop is one active stop.
type Stop struct {
	EntryID   *string `json:"entry_id"`
	Scope     *string `json:"scope"`
	Subject   *string `json:"subject"`
	RunID     *string `json:"run_id"`
	FindingID *string `json:"finding_id"`
	RuleID    *string `json:"rule_id"`
	ExpiresAt *string `json:"expires_at"`
}

// Usage is the stop list's use of its bounds.
type Usage struct {
	Bytes    *uint64 `json:"bytes"`
	MaxBytes *uint64 `json:"max_bytes"`
	Lines    *uint64 `json:"lines"`
	MaxLines *uint64 `json:"max_lines"`
}

// StopPolls is what the stop list's reader counted, its failures by cause.
type StopPolls struct {
	Made   *uint64           `json:"made"`
	Failed map[string]uint64 `json:"failed"`
}

// StopsSigned is the signed list in force and who signed it and its route.
type StopsSigned struct {
	Serial       *int64  `json:"serial"`
	Subject      *string `json:"subject"`
	KeyID        *string `json:"key_id"`
	RouteSubject *string `json:"route_subject"`
	RouteKeyID   *string `json:"route_key_id"`
}

// Listener is the listener's authenticator.
type Listener struct {
	Authenticator   *string `json:"authenticator"`
	Principals      *uint64 `json:"principals"`
	Refused         *uint64 `json:"refused"`
	PrincipalSource *string `json:"principal_source"`
}
