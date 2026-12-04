package observe

import (
	"time"

	observev1 "github.com/guardana/control/api/gen/go/guardana/control/observe/v1alpha1"
)

// Attribution is what JoinCaller makes of one connection against one run.
// The zero value is Unattributed, so an answer nobody gave attributes
// nothing.
type Attribution int

const (
	// Unattributed is a connection that is not the run's, or whose source
	// cannot say whose it is.
	Unattributed Attribution = iota
	// Attributed is a connection the run made within its window.
	Attributed
	// OutsideWindow is a connection whose authenticated caller is the run, at
	// a time outside the run's window: a proxy may keep a credential cached
	// after the run closed.
	OutsideWindow
	// UnknownRun is a connection whose caller is the run, when the run's
	// record or the connection's time cannot place it. It is never no egress.
	UnknownRun
)

// RunWindow is what a run's record says of when the run could make a
// connection. Its zero value attributes nothing.
type RunWindow struct {
	ID, Tenant, Project string
	// ClosedAt is zero while the run is open.
	OpenedAt, ExpiresAt, ClosedAt time.Time
	// Readable is false when the record could not be read, or is pruned.
	Readable bool
}

// JoinCaller joins a connection of an egress access log to a run, as ADR-0094
// items 4 and 6 say. A connection is the run's only when the descriptor and
// the observation both name the egress kind and the same source, both rest
// its caller on the proxy's authentication and both declare the source
// independent; the proxy did not refuse the authentication (status 407); the
// caller is exactly the run's id; the run's record was read; tenant and
// project are the run's; and its event time is at or after the run opened and
// before the earlier of its expiry and its close.
func JoinCaller(desc *observev1.SourceDescriptor, o *observev1.Observation, run RunWindow) Attribution {
	c := o.GetConnection()
	switch {
	case !egressConnection(desc, o),
		!authenticated(desc, o),
		!independent(desc, o),
		c.GetHttpStatus() == 407,
		!ValidRunID(c.GetCaller()),
		c.GetCaller() != run.ID:
		return Unattributed
	case !run.Readable:
		return UnknownRun
	case desc.GetTenantId() != run.Tenant || o.GetTenantId() != run.Tenant,
		desc.GetProjectId() != run.Project || o.GetProjectId() != run.Project:
		return Unattributed
	case !o.GetEventTime().IsValid():
		return UnknownRun
	}
	return run.place(o.GetEventTime().AsTime())
}

// place says whether t falls in the run's window.
func (run RunWindow) place(t time.Time) Attribution {
	end := run.ExpiresAt
	if !run.ClosedAt.IsZero() && run.ClosedAt.Before(end) {
		end = run.ClosedAt
	}
	if !t.Before(run.OpenedAt) && t.Before(end) {
		return Attributed
	}
	return OutsideWindow
}

// egressConnection reports a connection that the descriptor's own egress
// source recorded.
func egressConnection(desc *observev1.SourceDescriptor, o *observev1.Observation) bool {
	return desc.GetKind() == KindEgressAccessLog && RecordKind(o.GetSource()) == KindEgressAccessLog &&
		o.GetSubject().GetKind() == observev1.SubjectKind_SUBJECT_KIND_CONNECTION && o.GetConnection() != nil &&
		o.GetSource().GetSourceId() == desc.GetSourceId()
}

// authenticated reports a caller that rests on the proxy's authentication by
// what the descriptor declares and by what the observation was imported
// under: a line imported under an earlier descriptor keeps that one's basis.
func authenticated(desc *observev1.SourceDescriptor, o *observev1.Observation) bool {
	const want = observev1.CallerBasis_CALLER_BASIS_AUTHENTICATED
	return CallerBasisOf(desc.GetEgressAccessLog().GetCallerBasis()) == want &&
		CallerBasisOf(o.GetConnection().GetCallerBasis()) == want
}

// independent reports a source the agent cannot write, by the descriptor and
// by the observation alike.
func independent(desc *observev1.SourceDescriptor, o *observev1.Observation) bool {
	const want = observev1.Trust_TRUST_INDEPENDENT
	return TrustOf(desc.GetTrust()) == want && TrustOf(o.GetSource().GetTrust()) == want
}
