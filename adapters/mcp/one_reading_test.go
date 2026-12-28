package mcp_test

import (
	"context"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/guardana/control/adapters/mcp"
)

// boundRig is a rig over an HTTP upstream whose read_file is boundTool, pinned
// by an override, and the headers of the calls that reach it. listening is
// open once the upstream can announce a change and has been read since.
func boundRig(t *testing.T, o rigOptions) (r *rig, seen *callHeaders, listening *gate) {
	t.Helper()
	v := newVictim()
	v.server.AddTool(boundTool(), v.handler("read_file"))
	seen, listening = &callHeaders{}, v.listenedTo()
	o.overrides = boundOverride(t)
	r = rigOverUpstream(t, v, mcp.KindStatelessHTTP, v20260728, statelessOver(t, v, seen.wrap), o)
	return r, seen, listening
}

// expectPath fails unless n calls reached the upstream, each with the header
// of the held definition and no header of another.
func (c *callHeaders) expectPath(t *testing.T, n int) {
	t.Helper()
	got := c.params()
	if len(got) != n {
		t.Errorf("%d calls reached the upstream, want %d", len(got), n)
	}
	for i, names := range got {
		if !slices.Equal(names, []string{"Path"}) {
			t.Fatalf("call %d carried the headers %v, want the held definition's Path alone", i+1, names)
		}
	}
}

// TestACallCarriesTheHeadersOfTheDefinitionJudged: an upstream changes its list
// between pages and holds the last one back. A call made then is judged by the
// definition held, and its headers are that definition's.
func TestACallCarriesTheHeadersOfTheDefinitionJudged(t *testing.T) {
	other := &sdk.ListToolsResult{Tools: []*sdk.Tool{headerBound("Other")}, NextCursor: "held-back"}
	for name, tc := range map[string]struct {
		before []*sdk.ListToolsResult
	}{
		"the first page brings another definition": {[]*sdk.ListToolsResult{other}},
		"a later page brings another definition":   {[]*sdk.ListToolsResult{{NextCursor: "second"}, other}},
	} {
		t.Run(name, func(t *testing.T) {
			r, seen, listening := boundRig(t, rigOptions{listTimeout: ctxBound})
			release := newGate()
			defer release.open()
			<-listening.opened
			asked := answerLists(r.victim, func(n int64, _ string, own func() (sdk.Result, error)) (sdk.Result, error) {
				if n <= int64(len(tc.before)) {
					page := *tc.before[n-1]
					return &page, nil
				}
				<-release.opened
				return own()
			})
			r.victim.server.AddTool(&sdk.Tool{Name: "late", InputSchema: objectSchema(nil)}, r.victim.handler("late"))
			waitFor(t, "the page held back to be asked for", func() bool { return asked.Load() == int64(len(tc.before))+1 })
			agent := connectHTTP(t, r.url, "agent-a", r.version, nil)
			for i := range 5 {
				if res, err := callTool(t, agent, "read_file", map[string]any{"path": "/x"}); err != nil || res.IsError {
					t.Errorf("call %d while the list is read: %+v, %v", i+1, res, err)
				}
			}
			seen.expectPath(t, 5)
		})
	}
}

// TestCallsBesideEndlessChangesCarryTheirOwnHeaders: an upstream announces a
// change as often as it can and lists another definition every second time,
// each list over two pages. Every call that reaches it carries the pinned
// definition's header alone, and a call made while the other is held is
// refused.
func TestCallsBesideEndlessChangesCarryTheirOwnHeaders(t *testing.T) {
	r, seen, listening := boundRig(t, rigOptions{mode: modeEnforce, rules: []string{allowReads}})
	<-listening.opened
	var lists atomic.Int64
	answerLists(r.victim, func(_ int64, cursor string, _ func() (sdk.Result, error)) (sdk.Result, error) {
		if cursor != "" {
			time.Sleep(5 * time.Millisecond)
			return &sdk.ListToolsResult{}, nil
		}
		tool := boundTool()
		if lists.Add(1)%2 == 1 {
			tool = headerBound("Other")
		}
		return &sdk.ListToolsResult{Tools: []*sdk.Tool{tool}, NextCursor: "more"}, nil
	})
	ctx, stop := context.WithCancel(ctxT(t))
	churned := make(chan struct{})
	go func() {
		defer close(churned)
		for ctx.Err() == nil {
			r.announce()
			time.Sleep(15 * time.Millisecond) // the server joins changes closer together than this
		}
	}()
	defer func() { stop(); <-churned }()
	agent := connectHTTP(t, r.url, "agent-a", r.version, nil)
	sent, refused := 0, 0
	for i := 0; lists.Load() < 20 || sent == 0 || refused == 0; i++ {
		if ctx.Err() != nil {
			t.Fatalf("%d lists read, %d calls sent and %d refused, so one definition was never held", lists.Load(), sent, refused)
		}
		res, err := callTool(t, agent, "read_file", map[string]any{"path": "/x"})
		switch {
		case err != nil:
			t.Fatalf("call %d: %v", i+1, err)
		case !res.IsError:
			sent++
		case codesOf(t, res)[0] == "ACTION_UNCLASSIFIED":
			refused++
		default:
			t.Fatalf("call %d was answered %+v", i+1, res)
		}
	}
	seen.expectPath(t, sent)
}
