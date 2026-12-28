package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/guardana/control/internal/gatewayconfig"
	"github.com/guardana/control/internal/healthanswer"
	"github.com/guardana/control/internal/pause"
	"github.com/guardana/control/internal/policywatch"
)

// healthPoll is how often a wait on the plane asks.
const healthPoll = 20 * time.Millisecond

// The protocol revision each HTTP listener serves.
var listenerProtocol = map[string]string{
	gatewayconfig.ListenerStatelessHTTP: "2026-07-28",
	gatewayconfig.ListenerStatefulHTTP:  "2025-11-25",
}

// planeTarget is where a runner reaches the plane its configuration names.
// approvals is empty when the plane keeps its holds in memory, and pauseFile
// when it reads no pause file.
type planeTarget struct {
	mcpURL, protocol, healthURL string
	approvals, pauseFile        string
	// operatorKey and inbox sign an answer where the plane holds under the
	// signed authority and the runner was handed an operator's key; dev
	// alone hands one over. roster and rootKey are the plane's own, which a
	// signed pause write judges the file it starts from by.
	operatorKey, inbox string
	roster, rootKey    string
	callTimeout        time.Duration
}

// targetOf takes everything a runner reaches from the plane's own
// configuration and from nowhere else.
func targetOf(cfg *gatewayconfig.Config) (planeTarget, error) {
	protocol, ok := listenerProtocol[cfg.Listener.Kind]
	if !ok {
		return planeTarget{}, fmt.Errorf("listener.kind is %s, and a scenario reaches a plane over HTTP", cfg.Listener.Kind)
	}
	if cfg.Health.Address == "" {
		return planeTarget{}, errors.New("health.address is empty, and a scenario reads the plane's /healthz")
	}
	t := planeTarget{
		mcpURL: "http://" + cfg.Listener.Address, protocol: protocol,
		healthURL: "http://" + cfg.Health.Address + "/healthz", pauseFile: cfg.Resolve(cfg.Pause.File),
		callTimeout: cfg.Upstream.CallTimeout,
	}
	if cfg.Approvals.Authority == gatewayconfig.AuthorityDirectory || cfg.Approvals.Authority == gatewayconfig.AuthoritySigned {
		t.approvals = cfg.Resolve(cfg.Approvals.Dir)
	}
	if cfg.Approvals.Authority == gatewayconfig.AuthoritySigned {
		t.roster, t.rootKey = cfg.Resolve(cfg.Trust.Roster), cfg.Resolve(cfg.Trust.RootPublicKey)
	}
	return t, nil
}

// planeState is what one /healthz answer says, with every counter a runner
// judges by present: an answer missing one is refused, never read as zero.
type planeState struct {
	status         int
	mode           string
	halted         bool
	bundleID       string
	digest         string
	admitted       uint64
	unacknowledged uint64
	quarantined    uint64
	acknowledged   uint64
	partial        uint64
	pauseState     string
	pauseCause     string
	entries        int
	// polls is the pause file's completed reads, or -1 where nothing reads it.
	polls int64
	// freshness is how the plane's policy stands.
	freshness string
}

// health reads /healthz once. A status other than 200 is returned with what
// the body says, and it is the caller's to refuse.
func (r *runner) health(ctx context.Context) (planeState, error) {
	ctx, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, r.plane.healthURL, nil)
	if err != nil {
		return planeState{}, err
	}
	resp, err := r.http.Do(req)
	if err != nil {
		return planeState{}, fmt.Errorf("reading /healthz: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	a, err := healthanswer.Read(resp.Body)
	if err != nil {
		return planeState{}, fmt.Errorf("/healthz answered %d, which is not read: %w", resp.StatusCode, err)
	}
	return stateOf(resp.StatusCode, a)
}

// missing names the first member the runner reads that a lacks, or is empty
// when it carries every one.
func missing(a healthanswer.Answer) string {
	switch {
	case textOf(a.Bundle.Digest) == "":
		return "bundle.digest"
	case a.Halted == nil:
		return "halted"
	case a.Pipeline.Admitted == nil:
		return "pipeline.admitted"
	case a.Spool.Unacknowledged == nil || a.Spool.QuarantinedRecords == nil:
		return "the spool's counters"
	case a.Exporter.Acknowledged == nil || a.Exporter.PartialRejected == nil:
		return "the exporter's counters"
	case a.Pause.Entries == nil:
		return "pause.entries"
	case textOf(a.Policy.Freshness) == "":
		return "policy.freshness"
	}
	return ""
}

// textOf is s, or empty where the answer does not carry it.
func textOf(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func stateOf(status int, a healthanswer.Answer) (planeState, error) {
	if name := missing(a); name != "" {
		return planeState{}, fmt.Errorf("/healthz answered %d without %s", status, name)
	}
	s := planeState{
		status: status, mode: textOf(a.Mode), bundleID: textOf(a.Bundle.ID), digest: *a.Bundle.Digest,
		halted: *a.Halted, admitted: *a.Pipeline.Admitted,
		unacknowledged: *a.Spool.Unacknowledged, quarantined: *a.Spool.QuarantinedRecords,
		acknowledged: *a.Exporter.Acknowledged, partial: *a.Exporter.PartialRejected,
		pauseState: textOf(a.Pause.State), pauseCause: textOf(a.Pause.Cause), entries: *a.Pause.Entries, polls: -1,
		freshness: *a.Policy.Freshness,
	}
	if a.Pause.Polls.Made != nil {
		s.polls = *a.Pause.Polls.Made
	}
	return s, nil
}

// serving reads /healthz and refuses any answer but 200 from a plane that is
// not halted and whose policy is confirmed: a scenario's verdicts are a
// confirmed policy's, and under a policy that is not confirmed every mode but
// OBSERVE blocks every material call. A pause state unknown only because the
// plane's last read aged past its bound, or because a signed read outran the
// one interval it is held to, is a read running late on a busy machine: it is
// read again until the timeout, and any other cause is refused at once.
func (r *runner) serving(ctx context.Context) (planeState, error) {
	deadline := time.Now().Add(r.timeout)
	for {
		s, err := r.health(ctx)
		switch {
		case err != nil:
			return planeState{}, err
		case s.status == http.StatusOK && !s.halted:
			return s.confirmed()
		case !s.halted && s.pauseState == pause.Unknown.String() && lateRead(s.pauseCause) &&
			time.Now().Before(deadline):
			if err := pauseFor(ctx, healthPoll); err != nil {
				return planeState{}, err
			}
			continue
		}
		return planeState{}, fmt.Errorf("/healthz answered %d, halted %t, pause %s", s.status, s.halted, s.pauseState)
	}
}

// lateRead says a pause state is unknown for a cause a later read clears on
// its own: the last read aged past its bound, or a signed read's roster and
// floor did not answer within its interval.
func lateRead(cause string) bool {
	return cause == string(pause.CauseStale) || cause == string(pause.CauseAuthority)
}

// confirmed is s, or a refusal when the plane's policy is not confirmed.
func (s planeState) confirmed() (planeState, error) {
	if s.freshness != policywatch.Confirmed.String() {
		return planeState{}, fmt.Errorf("/healthz answered %d with the policy %s; a scenario runs against a confirmed policy only", s.status, s.freshness)
	}
	return s, nil
}

// drained waits until the spool holds nothing unacknowledged, which is when
// the collector has written every record of the step, and refuses a spool
// that quarantined a record or an exporter a collector partly refused since
// base: either is a record the trail file will never hold.
func (r *runner) drained(ctx context.Context, base planeState) (planeState, error) {
	deadline := time.Now().Add(r.timeout)
	for {
		s, err := r.serving(ctx)
		switch {
		case err != nil:
			return planeState{}, err
		case s.quarantined != base.quarantined:
			return planeState{}, fmt.Errorf("the spool quarantined %d record(s) the trail file will never hold", s.quarantined-base.quarantined)
		case s.partial != base.partial:
			return planeState{}, fmt.Errorf("the collector dropped %d record(s) of requests it otherwise accepted", s.partial-base.partial)
		case s.unacknowledged == 0:
			return s, nil
		case time.Now().After(deadline):
			return planeState{}, fmt.Errorf("the spool still holds %d unacknowledged bytes after %v", s.unacknowledged, r.timeout)
		}
		if err := pauseFor(ctx, healthPoll); err != nil {
			return planeState{}, err
		}
	}
}

// pauseRead waits until the plane has completed two reads of its pause file
// after the write, since the read in progress may have begun before it, and
// shows entries entries in force.
func (r *runner) pauseRead(ctx context.Context, entries int) error {
	first, err := r.serving(ctx)
	if err != nil {
		return err
	}
	if first.polls < 0 {
		return errors.New("/healthz counts no read of the pause file")
	}
	want := pause.Clear.String()
	if entries > 0 {
		want = pause.Paused.String()
	}
	deadline := time.Now().Add(r.timeout)
	for s := first; ; {
		if s.polls >= first.polls+2 && s.pauseState == want && s.entries == entries {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("after %v the plane read the pause file %d time(s) since the write, as %s with %d entries; want 2 reads and %s with %d",
				r.timeout, s.polls-first.polls, s.pauseState, s.entries, want, entries)
		}
		if err := pauseFor(ctx, healthPoll); err != nil {
			return err
		}
		if s, err = r.serving(ctx); err != nil {
			return err
		}
	}
}

func pauseFor(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}
