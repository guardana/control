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
	// record, its window, the connection's time or the proxy's status cannot
	// place it. It is never no egress.
	UnknownRun
	// Unnamed is a connection the proxy let through within the run's window
	// that names no run: the proxy cannot say it was not the run's.
	Unnamed
)

// RunWindow is what a run's record says of when the run could make a
// connection. Its zero value attributes nothing.
type RunWindow struct {
	ID, Tenant, Project string
	// ClosedAt is zero while the run is open, and Closed says whether the
	// record says it was closed.
	OpenedAt, ExpiresAt, ClosedAt time.Time
	Closed                        bool
	// Readable is false when the record could not be read, or is pruned.
	Readable bool
}

// Bounds is the run's window, from its opening to the earlier of its expiry
// and its close, the end excluded. It is not known, and ok is false, when the
// record does not give an opening or an expiry, when it closed before it
// opened, or when its close time and its closed state disagree.
func (w RunWindow) Bounds() (start, end time.Time, ok bool) {
	switch {
	case w.OpenedAt.IsZero(), w.ExpiresAt.IsZero():
		return time.Time{}, time.Time{}, false
	case !w.ClosedAt.IsZero() && w.ClosedAt.Before(w.OpenedAt):
		return time.Time{}, time.Time{}, false
	case w.Closed == w.ClosedAt.IsZero():
		return time.Time{}, time.Time{}, false
	}
	end = w.ExpiresAt
	if !w.ClosedAt.IsZero() && w.ClosedAt.Before(end) {
		end = w.ClosedAt
	}
	return w.OpenedAt, end, true
}

// JoinCaller joins a connection of an egress access log to a run, as ADR-0094
// items 4 and 6 say. Only a connection the descriptor and the observation
// both say came from the same independent egress source, resting its caller
// on the proxy's authentication, and that the proxy did not refuse (status
// 407) is judged; any other is Unattributed, and so is one naming another
// run. One naming the run is Attributed when the record was read, tenant and
// project are the run's, the proxy's status is known and its event time falls
// within the window Bounds gives; OutsideWindow when the time falls outside
// it; and UnknownRun when the record, the window, the time or the status
// cannot place it. One naming no run is Unnamed when the record places its
// time within the window, and Unattributed otherwise.
func JoinCaller(desc *observev1.SourceDescriptor, o *observev1.Observation, run RunWindow) Attribution {
	c := o.GetConnection()
	named := ValidRunID(c.GetCaller())
	switch {
	case !egressConnection(desc, o),
		!authenticated(desc, o),
		!independent(desc, o),
		c.GetHttpStatus() == 407,
		named && c.GetCaller() != run.ID:
		return Unattributed
	case !run.Readable:
		return unplaced(named)
	case desc.GetTenantId() != run.Tenant || o.GetTenantId() != run.Tenant,
		desc.GetProjectId() != run.Project || o.GetProjectId() != run.Project:
		return Unattributed
	}
	return place(o, run, named)
}

// place is where a connection of the run's tenant and project, judged by
// JoinCaller, falls against the window the run's record gives.
func place(o *observev1.Observation, run RunWindow, named bool) Attribution {
	start, end, ok := run.Bounds()
	if !ok || !o.GetEventTime().IsValid() {
		return unplaced(named)
	}
	t := o.GetEventTime().AsTime()
	inside := !t.Before(start) && t.Before(end)
	switch {
	case !named && inside:
		return Unnamed
	case !named:
		return Unattributed
	case o.GetConnection().GetHttpStatus() == 0:
		return UnknownRun
	case inside:
		return Attributed
	}
	return OutsideWindow
}

// unplaced is a connection the run's record or its time cannot place: one
// naming the run is unknown, and one naming none is not known to be in the
// run's window.
func unplaced(named bool) Attribution {
	if named {
		return UnknownRun
	}
	return Unattributed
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
// A line with no caller carries basis none whatever the descriptor says.
func authenticated(desc *observev1.SourceDescriptor, o *observev1.Observation) bool {
	const want = observev1.CallerBasis_CALLER_BASIS_AUTHENTICATED
	c := o.GetConnection()
	basis := CallerBasisOf(c.GetCallerBasis())
	return CallerBasisOf(desc.GetEgressAccessLog().GetCallerBasis()) == want &&
		(basis == want || (basis == observev1.CallerBasis_CALLER_BASIS_NONE && c.GetCaller() == ""))
}

// independent reports a source the agent cannot write, by the descriptor and
// by the observation alike.
func independent(desc *observev1.SourceDescriptor, o *observev1.Observation) bool {
	const want = observev1.Trust_TRUST_INDEPENDENT
	return TrustOf(desc.GetTrust()) == want && TrustOf(o.GetSource().GetTrust()) == want
}
