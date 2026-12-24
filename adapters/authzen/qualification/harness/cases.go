package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"regexp"
	"slices"
	"time"
)

// The phases a case runs in: with the decision point serving, through the
// plane under dev, and after the decision point stopped.
const (
	phaseLive    = "live"
	phaseGateway = "gateway"
	phaseStopped = "stopped"
)

// caseSet is cases.json: the one file whose digest the result names, so every
// expectation, the end-to-end policy and its scenarios included, lives in it.
type caseSet struct {
	About         string          `json:"about"`
	Timeout       string          `json:"timeout"`
	GatewayPolicy json.RawMessage `json:"gateway_policy"`
	Cases         []qualCase      `json:"cases"`

	timeout time.Duration
}

type qualCase struct {
	ID        string          `json:"id"`
	Phase     string          `json:"phase"`
	Ask       *question       `json:"ask,omitempty"`
	Discovery bool            `json:"discovery,omitempty"`
	Scenario  json.RawMessage `json:"scenario,omitempty"`
	Expected  string          `json:"expected"`
	Kernel    string          `json:"kernel"`
}

type question struct {
	Subject       entity   `json:"subject"`
	Action        string   `json:"action"`
	Resource      entity   `json:"resource"`
	Informational []string `json:"informational,omitempty"`
}

type entity struct {
	Type string `json:"type"`
	ID   string `json:"id"`
}

// A case id becomes a scenario's file name, which the scenario reader holds
// to this pattern.
var caseID = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,63}$`)

// Each kind of case has its own outcomes: an ask reads as the kernel's input
// states, discovery as CheckDiscovery's verdicts, a scenario as the runner's.
var (
	askOutcomes       = []string{"allowed", "denied", "denied with obligations", "timeout", "unavailable", "answer refused"}
	discoveryOutcomes = []string{"agrees", "disagrees", "unknown"}
	scenarioOutcomes  = []string{"passed", "failed", "could not run"}
)

// loadCases reads and checks the case set; it refuses an unknown member, so a
// misspelt expectation cannot pass as an absent one.
func loadCases(path string) (*caseSet, []byte, error) {
	raw, err := os.ReadFile(path) //nolint:gosec // G304: the case set the operator names
	if err != nil {
		return nil, nil, err
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var set caseSet
	if err := dec.Decode(&set); err != nil {
		return nil, nil, fmt.Errorf("%s: %w", path, err)
	}
	if dec.More() {
		return nil, nil, fmt.Errorf("%s: more than one document", path)
	}
	if err := set.check(); err != nil {
		return nil, nil, fmt.Errorf("%s: %w", path, err)
	}
	return &set, raw, nil
}

func (s *caseSet) check() error {
	d, err := time.ParseDuration(s.Timeout)
	if err != nil || d <= 0 {
		return fmt.Errorf("timeout %q is not a positive duration", s.Timeout)
	}
	s.timeout = d
	if len(s.Cases) == 0 {
		return errors.New("no case")
	}
	seen := map[string]bool{}
	for _, c := range s.Cases {
		if !caseID.MatchString(c.ID) || seen[c.ID] {
			return fmt.Errorf("case id %q is malformed or repeated", c.ID)
		}
		seen[c.ID] = true
		if c.Kernel == "" {
			return fmt.Errorf("case %s states nothing the kernel must do", c.ID)
		}
		if err := c.checkShape(); err != nil {
			return fmt.Errorf("case %s: %w", c.ID, err)
		}
		if c.Phase == phaseGateway && len(s.GatewayPolicy) == 0 {
			return fmt.Errorf("case %s runs through the plane and the set holds no gateway_policy", c.ID)
		}
	}
	return nil
}

// checkShape holds a case to exactly one kind, a phase that kind runs in, and
// an expectation among that kind's outcomes.
func (c qualCase) checkShape() error {
	if c.kinds() != 1 {
		return errors.New("a case is exactly one of ask, discovery and scenario")
	}
	switch {
	case c.Ask != nil:
		if c.Phase != phaseLive && c.Phase != phaseStopped {
			return fmt.Errorf("an ask runs live or stopped, not %q", c.Phase)
		}
		if c.Ask.Subject.ID == "" || c.Ask.Action == "" || c.Ask.Resource.ID == "" {
			return errors.New("an ask names a subject id, an action and a resource id")
		}
		return expectOneOf(c.Expected, askOutcomes)
	case c.Discovery:
		if c.Phase != phaseLive {
			return fmt.Errorf("discovery runs live, not %q", c.Phase)
		}
		return expectOneOf(c.Expected, discoveryOutcomes)
	}
	if c.Phase != phaseGateway {
		return fmt.Errorf("a scenario runs in the gateway phase, not %q", c.Phase)
	}
	return expectOneOf(c.Expected, scenarioOutcomes)
}

func (c qualCase) kinds() int {
	n := 0
	for _, has := range []bool{c.Ask != nil, c.Discovery, len(c.Scenario) > 0} {
		if has {
			n++
		}
	}
	return n
}

func expectOneOf(expected string, outcomes []string) error {
	if !slices.Contains(outcomes, expected) {
		return fmt.Errorf("expected %q is none of %q", expected, outcomes)
	}
	return nil
}
