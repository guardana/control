package main

import (
	"context"
	"errors"
	"testing"
)

// TestAnExporterThatEndsByItselfIsAnError: whether or not its run names a
// cause, and one that ends when it is told to is none.
func TestAnExporterThatEndsByItselfIsAnError(t *testing.T) {
	broke := errors.New("broke")
	none := func() counters { return counters{} }
	for name, c := range map[string]struct {
		run   func(context.Context) error
		early bool
		want  error
	}{
		"told to":           {func(ctx context.Context) error { <-ctx.Done(); return nil }, false, nil},
		"told to and broke": {func(ctx context.Context) error { <-ctx.Done(); return broke }, false, broke},
		"broke":             {func(context.Context) error { return broke }, true, broke},
		"returned":          {func(context.Context) error { return nil }, true, errEndedEarly},
	} {
		e := startRun(c.run, none)
		if c.early {
			<-e.done
		}
		if err := e.stop(); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", name, err, c.want)
		}
	}
}

// TestCountersSince: what moved is counted from the last look, by class, and a
// class that stood still is not named.
func TestCountersSince(t *testing.T) {
	before := counters{acknowledged: 2, refused: 1, retried: map[string]uint64{"auth": 3, "server": 1}}
	now := counters{acknowledged: 5, refused: 1, retried: map[string]uint64{"auth": 3, "server": 4}}
	got := now.since(before)
	if got.acknowledged != 3 || got.refused != 0 || len(got.retried) != 1 || got.retried["server"] != 3 {
		t.Errorf("moved by %+v", got)
	}
	for _, c := range []struct {
		e    expect
		want bool
	}{
		{expect{Acknowledged: 3, MinRetries: 3}, true}, {expect{Acknowledged: 4}, false}, {expect{Refused: 1}, false}, {expect{MinRetries: 4}, false},
	} {
		if got.reached(c.e) != c.want {
			t.Errorf("%+v reached %+v: %v, want %v", got, c.e, !c.want, c.want)
		}
	}
}
