//go:build twoaccounts && unix

package main

import (
	"bufio"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	controlv1 "github.com/guardana/control/api/gen/go/guardana/control/v1"
	"github.com/guardana/control/internal/approvals"
	"github.com/guardana/control/internal/approvals/inbox"
	"github.com/guardana/control/internal/core"
	"github.com/guardana/control/internal/gateway"
	"github.com/guardana/control/internal/gatewayconfig"
	"github.com/guardana/control/internal/operators"
	"github.com/guardana/control/internal/pause"
	"github.com/guardana/control/internal/policy"
	"github.com/guardana/control/internal/policy/bundle"
	"github.com/guardana/control/internal/policykey"
	"github.com/guardana/control/internal/reaction"
	"github.com/guardana/control/internal/reaction/stoplist"
	"github.com/guardana/control/internal/reaction/stopwrite"
	"github.com/guardana/control/internal/runs"
	"github.com/guardana/control/internal/trust"
)

// isoWrite is one act of an operator's account on the plane under Dir,
// signed with Key: an answer to Hold, a copy of the answer file From under
// Hold, a pause or its lift, a run, a new stop list or a stop of Run.
type isoWrite struct {
	What, Dir, Key, Hold, From, Run string
}

func isoWriteAs(t *testing.T, raw string) int {
	var w isoWrite
	if err := json.Unmarshal([]byte(raw), &w); err != nil {
		t.Fatal(err)
	}
	var o isoOutcome
	var err error
	pauseFile := filepath.Join(w.Dir, "pause", "pause.json")
	switch w.What {
	case "answer":
		o.Detail, err = isoAnswer(w)
	case "copy-answer":
		o.Detail, err = isoCopyAnswer(w)
	case "pause":
		_, err = pause.AddSigned(t.Context(), pauseFile,
			pause.Entry{ID: "g", Scope: pause.Scope{Kind: pause.ScopeGlobal}, CreatedAt: time.Now().UTC()}, signerOf(w.Key))
	case "unpause":
		_, err = pause.RemoveSigned(t.Context(), pauseFile, "g", signerOf(w.Key))
	case "run":
		o.Token, err = isoOpenRun(t, w)
	case "list":
		err = isoWriteList(w, isoRoute(t, w.Dir))
	case "stop":
		_, _, _, err = stopwrite.AppendFinding(t.Context(), filepath.Join(w.Dir, "stops"), isoRoute(t, w.Dir), time.Now,
			func(now time.Time) (reaction.Stop, error) { return stopOf(w.Run, fixtureFinding, now), nil })
	default:
		t.Fatalf("no act %q", w.What)
	}
	if err != nil {
		return isoTell(isoOf(err, isoRefused))
	}
	o.State = isoAccepted
	return isoTell(o)
}

// isoAnswer signs an approval of w.Hold with w.Key, files it in the inbox
// and returns the name it is filed under.
func isoAnswer(w isoWrite) (string, error) {
	r, err := approvals.OpenReader(filepath.Join(w.Dir, recordsDir))
	if err != nil {
		return "", err
	}
	rec, err := r.Held(context.Background(), w.Hold)
	if err = errors.Join(err, r.Close()); err != nil {
		return "", err
	}
	ans, err := approvals.AnswerFor(rec, approvals.DecisionApprove, "", time.Now(), policykey.KeyID(signedTestPublic(w.Key)))
	if err != nil {
		return "", err
	}
	body, err := approvals.MarshalAnswer(ans)
	if err != nil {
		return "", err
	}
	sig, err := bundle.SignBytesAs(operators.AnswerPayloadType, body, signedTestKey(w.Key))
	if err != nil {
		return "", err
	}
	file, err := inbox.MarshalAnswerFile(policy.StatementEnvelope{
		PayloadType: operators.AnswerPayloadType, Payload: body,
		Signatures: []policy.StatementSignature{{KeyID: ans.KeyID, Signature: sig}},
	})
	if err != nil {
		return "", err
	}
	name, err := inbox.AnswerFileName(ans.ApprovalID, approvals.AnswerLabel(ans))
	if err != nil {
		return "", err
	}
	return name, isoFile(w.Dir, name, file)
}

// isoCopyAnswer files the bytes of the answer w.From under w.Hold's id.
func isoCopyAnswer(w isoWrite) (string, error) {
	raw, err := os.ReadFile(filepath.Join(w.Dir, "inbox", w.From))
	if err != nil {
		return "", err
	}
	_, label, ok := strings.Cut(w.From, ".")
	if !ok {
		return "", fmt.Errorf("%q names no answer file", w.From)
	}
	name := w.Hold + "." + label
	return name, isoFile(w.Dir, name, raw)
}

func isoFile(dir, name string, raw []byte) error {
	in, err := inbox.OpenInbox(filepath.Join(dir, "inbox"))
	if err != nil {
		return err
	}
	return errors.Join(in.File(name, raw), in.Close())
}

// isoOpenRun opens a run of the plane's own principal, signed with w.Key and
// judged by nobody, and returns its token.
func isoOpenRun(t *testing.T, w isoWrite) (string, error) {
	cfg, err := gatewayconfig.Load(filepath.Join(w.Dir, fixtureConfig), nil)
	if err != nil {
		return "", err
	}
	a, err := runs.OpenAdmin(t.Context(), filepath.Join(w.Dir, "runs"))
	if err != nil {
		return "", err
	}
	who := listenerRunIdentity(cfg)
	_, token, err := a.OpenSigned(t.Context(), runs.OpenRequest{Who: runs.Identity{
		ProjectID: cfg.ProjectID, TenantID: who.TenantID, PrincipalType: who.PrincipalType, PrincipalID: who.PrincipalID, AgentID: who.AgentID,
	}, TTL: time.Hour, Now: time.Now()}, runSigner(w.Key), takesAny{})
	return token, errors.Join(err, a.Close())
}

// isoRoute is the plane's route as its operators read it from the files.
func isoRoute(t *testing.T, dir string) reaction.Route {
	raw, err := os.ReadFile(filepath.Join(dir, "trust", "roster.json"))
	if err != nil {
		t.Fatal(err)
	}
	env, err := trust.ParseFile(raw)
	if err != nil {
		t.Fatal(err)
	}
	doc, err := trust.VerifyDocument(env, signedTestPublic("root"))
	if err != nil {
		t.Fatal(err)
	}
	return rosterRouteOf(t, doc, filepath.Join(dir, "route.json"), filepath.Join(dir, "stops"))
}

// isoWriteList puts a list of no stop whose header w.Key signs in place of
// the plane's. The product's writer judges the header before it writes, so
// the line is made here.
func isoWriteList(w isoWrite, route reaction.Route) error {
	h := reaction.HeaderFor(route, "lst-"+hex.EncodeToString(signedTestPublic(w.Key)[:16]))
	h.Signed = reaction.HeaderSigned{
		KeyID: policykey.KeyID(signedTestPublic(w.Key)), PlaneID: route.PlaneID(), TenantID: route.TenantID(), ProjectID: route.ProjectID(),
		File: route.Plane().ListFile, Serial: 1,
	}
	body, err := reaction.HeaderBody(h)
	if err != nil {
		return err
	}
	sig, err := bundle.SignBytesAs(reaction.SignedHeaderPayloadType, body, signedTestKey(w.Key))
	if err != nil {
		return err
	}
	line, err := reaction.SignedHeaderLine(reaction.Envelope{PayloadType: reaction.SignedHeaderPayloadType, Payload: body,
		Signatures: []reaction.Signature{{KeyID: h.Signed.KeyID, Signature: sig}}})
	if err != nil {
		return err
	}
	path := filepath.Join(w.Dir, "stops", stoplist.FileName)
	if err := os.Remove(path); err != nil {
		return err
	}
	return os.WriteFile(path, append(line, '\n'), 0o640) //nolint:gosec // G306: the plane's group reads the list
}

// isoAsk is one question to a running plane: a call on Resource within
// Token's run, that run alone, or a new read of the pause file or the stop
// list.
type isoAsk struct {
	Op, Resource, Token string
}

// isoPlaneAs builds the plane of the configuration at path as this account,
// with the start checks a served plane makes, prints what that came to and
// then answers one isoAsk a line until its input ends.
func isoPlaneAs(t *testing.T, path string) int {
	p, err := isoBuild(path)
	if err != nil {
		return isoTell(isoOf(err, isoUnavailable))
	}
	if code := isoTell(isoOutcome{State: isoAccepted}); code != 0 {
		return code
	}
	lines := bufio.NewScanner(os.Stdin)
	for lines.Scan() {
		var q isoAsk
		if err := json.Unmarshal(lines.Bytes(), &q); err != nil {
			t.Fatal(err)
		}
		var o isoOutcome
		switch q.Op {
		case "admit":
			o = isoAdmit(t, p, q.Token, q.Resource)
		case "run":
			o = isoOf(resolveOn(t, p, q.Token), isoUnavailable)
		case "pause":
			o = isoPauseOf(p.poller.Poll())
		case "stops":
			o = isoStopsOf(p.stops.poller.Poll())
		default:
			t.Fatalf("no question %q", q.Op)
		}
		if code := isoTell(o); code != 0 {
			return code
		}
	}
	if err := errors.Join(lines.Err(), p.close()); err != nil {
		t.Fatal(err)
	}
	return 0
}

func isoBuild(path string) (*plane, error) {
	cfg, err := gatewayconfig.Load(path, nil)
	if err != nil {
		return nil, err
	}
	return build(cfg, slog.New(slog.DiscardHandler), time.Now(), roleServe, "")
}

func isoPauseOf(s pause.Snapshot) isoOutcome {
	if s.State() == pause.Unknown {
		return isoOf(fmt.Errorf("pause.file: %s: %s", s.Cause(), s.Detail()), isoUnavailable)
	}
	by, _ := s.SignedBy()
	return isoOutcome{State: isoAccepted, Detail: s.State().String() + " by " + by.Subject}
}

func isoStopsOf(s reaction.Snapshot) isoOutcome {
	if s.State() == reaction.Unknown {
		return isoOf(fmt.Errorf("reaction.stops: %s: %s", s.Cause(), s.Detail()), isoUnavailable)
	}
	return isoOutcome{State: isoAccepted, Detail: s.State().String()}
}

// isoAdmit reads the pause file and the stop list again and takes one
// transfer on resource within token's run through the plane, closing it when
// it runs. A call held or denied is refused, and one the plane could not
// decide unavailable.
func isoAdmit(t *testing.T, p *plane, token, resource string) isoOutcome {
	p.poller.Poll()
	p.stops.poller.Poll()
	env := transferEnvelope(t, fmt.Sprintf("req-iso-%d", time.Now().UnixNano()))
	env.Resource.Id = resource
	run, err := planeRuns(p.cfg, p.runsDir).Resolve(context.Background(), token, listenerRunIdentity(p.cfg), time.Now())
	if err != nil {
		t.Fatalf("the run the call is made under: %v", err)
	}
	d := p.pipeline.Admit(context.Background(), gateway.Admission{Envelope: env, Arguments: transferArgs, Run: &run})
	codes := strings.Join(d.Decision.GetReasonCodes(), " ")
	o := isoOutcome{Answers: p.pipeline.Stats().Answers}
	switch d.Action {
	case core.Execute:
		closeExecution(t, p, d)
		o.State, o.Detail = isoAccepted, "EXECUTE "+codes
	case core.AwaitApproval:
		o.State, o.Detail, o.Hold = isoRefused, "AWAIT_APPROVAL "+codes, d.Pending.ApprovalID
	case core.Block:
		o.State, o.Detail = isoRefused, "BLOCK "+codes
		if d.Decision.GetVerdict() == controlv1.Verdict_VERDICT_INDETERMINATE {
			o.State = isoUnavailable
		}
	default:
		t.Fatalf("the call on %s came to %v, %s", resource, d.Action, codes)
	}
	return o
}

// isoPlane is a plane running as an account of its own.
type isoPlane struct {
	cmd  *exec.Cmd
	in   io.WriteCloser
	out  *bufio.Reader
	errs *lockedBuffer
}

// isoStarting starts the plane of the configuration at path as a and returns
// what its start came to; into, when set, is the plane it left running.
func isoStarting(t *testing.T, a account, path string, into *isoPlane) isoOutcome {
	t.Helper()
	p := isoPlane{cmd: a.command(t, "iso-plane", path), errs: &lockedBuffer{}}
	p.cmd.Stderr = p.errs
	in, err := p.cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := p.cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	p.in, p.out = in, bufio.NewReader(out)
	if err := p.cmd.Start(); err != nil {
		t.Fatalf("starting the plane as uid %d: %v", a.uid, err)
	}
	t.Cleanup(func() {
		_ = p.cmd.Process.Kill()
		_ = p.cmd.Wait()
	})
	o := p.answer(t, "the start")
	if into != nil {
		*into = p
	}
	return o
}

// isoStart is isoStarting of a plane that has to start.
func isoStart(t *testing.T, a account, path string) *isoPlane {
	t.Helper()
	var p isoPlane
	if o := isoStarting(t, a, path, &p); o.State != isoAccepted {
		t.Fatalf("the plane's start as uid %d: %q, %s", a.uid, o.State, o.Detail)
	}
	return &p
}

func (p *isoPlane) ask(t *testing.T, q isoAsk) isoOutcome {
	t.Helper()
	raw := isoJSON(t, q)
	if _, err := io.WriteString(p.in, raw+"\n"); err != nil {
		t.Fatalf("asking the plane %s: %v; it wrote %q", raw, err, p.errs.String())
	}
	return p.answer(t, raw)
}

// answer reads one outcome of the plane, for a minute at most.
func (p *isoPlane) answer(t *testing.T, what string) isoOutcome {
	t.Helper()
	kill := time.AfterFunc(time.Minute, func() { _ = p.cmd.Process.Kill() })
	line, err := p.out.ReadBytes('\n')
	kill.Stop()
	if err != nil {
		t.Fatalf("the plane's answer to %s: %v; it wrote %q %q", what, err, line, p.errs.String())
	}
	return isoRead(t, what, line)
}

// stop ends the plane's input and fails unless it closed cleanly.
func (p *isoPlane) stop(t *testing.T) {
	t.Helper()
	if err := p.in.Close(); err != nil {
		t.Fatal(err)
	}
	kill := time.AfterFunc(time.Minute, func() { _ = p.cmd.Process.Kill() })
	defer kill.Stop()
	if rest, err := io.ReadAll(p.out); err != nil || len(rest) != 0 {
		t.Fatalf("the plane's end: %q, %v; it wrote %q", rest, err, p.errs.String())
	}
	if err := p.cmd.Wait(); err != nil {
		t.Fatalf("the plane's end: %v; it wrote %q", err, p.errs.String())
	}
}
