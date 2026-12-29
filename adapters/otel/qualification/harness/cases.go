package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"time"
)

// The kinds of record a case sends.
const (
	recordsEvidence    = "evidence"
	recordsCheckpoints = "checkpoint"
)

// The authorities a collector's certificate is signed by: the one the
// exporter trusts, and one it does not know.
const (
	certTrusted  = "trusted"
	certStranger = "stranger"
)

// caseSet is cases.json: the one file whose digest the result names, so every
// expectation, and every setting that shapes a run, lives in it.
type caseSet struct {
	About          string     `json:"about"`
	RequestTimeout duration   `json:"request_timeout"`
	StepTimeout    duration   `json:"step_timeout"`
	Backoff        duration   `json:"backoff"`
	MaxBackoff     duration   `json:"max_backoff"`
	InFlight       int        `json:"in_flight"`
	Cases          []qualCase `json:"cases"`
}

// qualCase is one spool and what becomes of its records over the steps.
type qualCase struct {
	ID       string `json:"id"`
	Records  string `json:"records"`
	MaxBatch int    `json:"max_batch"`
	Steps    []step `json:"steps"`
	// Stored is the records the collector's files hold at the end, each once
	// unless MayRepeat, and Quarantined those the spool's quarantine holds.
	Stored      []int  `json:"stored"`
	MayRepeat   bool   `json:"may_repeat,omitempty"`
	Quarantined []int  `json:"quarantined"`
	Exporter    string `json:"exporter"`
}

// step starts or stops the case's collector, or leaves it as it is, appends
// one record for each size in Append and waits for what Expect names.
type step struct {
	Collector *collectorSettings `json:"collector,omitempty"`
	Stop      bool               `json:"stop,omitempty"`
	// Credential is whether the exporter sends the collector's token. An
	// exporter's headers are fixed, so a step that changes it runs a new one.
	Credential bool `json:"credential,omitempty"`
	// Append holds, for each new record, the bytes its line is padded by.
	Append []int  `json:"append,omitempty"`
	Expect expect `json:"expect"`
}

type collectorSettings struct {
	BearerToken        bool   `json:"bearer_token,omitempty"`
	MaxRequestBodySize int    `json:"max_request_body_size,omitempty"`
	MemoryLimitMiB     int    `json:"memory_limit_mib,omitempty"`
	Certificate        string `json:"certificate,omitempty"`
	// Settle is a wait between the first answer and the first record, for a
	// setting that acts only after a while.
	Settle duration `json:"settle,omitempty"`
}

// expect is what one step has to show. A list left out constrains nothing, and
// an empty one allows none.
type expect struct {
	Acknowledged uint64   `json:"acknowledged"`
	Refused      uint64   `json:"refused"`
	Retried      []string `json:"retried"`
	MinRetries   uint64   `json:"min_retries"`
	Statuses     []int    `json:"statuses"`
	Failures     []string `json:"failures"`
}

// duration is a time.Duration spelled as Go spells one.
type duration time.Duration

func (d *duration) UnmarshalJSON(raw []byte) error {
	var text string
	if err := json.Unmarshal(raw, &text); err != nil {
		return err
	}
	v, err := time.ParseDuration(text)
	if err != nil || v <= 0 {
		return fmt.Errorf("%q is not a positive duration", text)
	}
	*d = duration(v)
	return nil
}

func (d duration) of() time.Duration { return time.Duration(d) }

// A case id names a directory.
var caseID = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,63}$`)

// The classes of retry the exporter counts and the kinds of failure the
// harness tells apart.
var (
	retryClasses = []string{"transport", "peer", "redirect", "auth", "throttled", "server", "answer", "status"}
	failureKinds = []string{failedCertificate, failedTimeout, failedConnection}
)

// decodeOne reads raw as exactly one JSON document with no member into does
// not have.
func decodeOne(raw []byte, into any) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(into); err != nil {
		return err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return errors.New("more than one document")
	}
	return nil
}

// loadCases reads the case set in raw and checks it; it refuses an unknown
// member, so a misspelt expectation cannot pass as an absent one.
func loadCases(raw []byte) (*caseSet, error) {
	var set caseSet
	if err := decodeOne(raw, &set); err != nil {
		return nil, fmt.Errorf("the case set: %w", err)
	}
	if err := set.check(); err != nil {
		return nil, fmt.Errorf("the case set: %w", err)
	}
	return &set, nil
}

func (s *caseSet) check() error {
	if s.RequestTimeout == 0 || s.StepTimeout == 0 || s.Backoff == 0 || s.MaxBackoff == 0 || s.InFlight < 1 {
		return errors.New("request_timeout, step_timeout, backoff, max_backoff and in_flight are all required")
	}
	if len(s.Cases) == 0 {
		return errors.New("no case")
	}
	seen := map[string]bool{}
	for _, c := range s.Cases {
		if !caseID.MatchString(c.ID) || seen[c.ID] {
			return fmt.Errorf("case id %q is malformed or repeated", c.ID)
		}
		seen[c.ID] = true
		if err := c.check(); err != nil {
			return fmt.Errorf("case %s: %w", c.ID, err)
		}
	}
	return nil
}

func (c qualCase) check() error {
	switch {
	case c.Records != recordsEvidence && c.Records != recordsCheckpoints:
		return fmt.Errorf("records %q are neither %s nor %s", c.Records, recordsEvidence, recordsCheckpoints)
	case c.MaxBatch < 1:
		return errors.New("max_batch is not positive")
	case c.Exporter == "":
		return errors.New("states nothing the exporter must do")
	case c.Stored == nil || c.Quarantined == nil:
		return errors.New("stored and quarantined are both required")
	case len(c.Steps) == 0 || c.Steps[0].Collector == nil:
		return errors.New("the first step starts no collector")
	}
	return c.checkSteps()
}

func (c qualCase) checkSteps() error {
	records := 0
	for i, s := range c.Steps {
		if err := errors.Join(s.check(c.Records), s.Expect.check(c.Records)); err != nil {
			return fmt.Errorf("step %d: %w", i+1, err)
		}
		records += len(s.Append)
	}
	if records == 0 {
		return errors.New("appends no record")
	}
	for _, n := range slices.Concat(c.Stored, c.Quarantined) {
		if n < 1 || n > records {
			return fmt.Errorf("record %d is not one of the %d appended", n, records)
		}
	}
	return nil
}

func (s step) check(kind string) error {
	for _, pad := range s.Append {
		if pad < 0 || pad > 0 && kind == recordsCheckpoints {
			return fmt.Errorf("a record cannot be padded by %d bytes", pad)
		}
	}
	if s.Collector == nil {
		return nil
	}
	if s.Stop {
		return errors.New("a step stops the collector or starts one, not both")
	}
	return oneOf("certificate", []string{"", certTrusted, certStranger}, s.Collector.Certificate)
}

func (e expect) check(kind string) error {
	if e.Acknowledged+e.Refused+e.MinRetries == 0 {
		return errors.New("a step has to wait for an acknowledgement, a refusal or a retry")
	}
	if kind == recordsCheckpoints && (e.Retried != nil || e.MinRetries > 0) {
		return errors.New("the exporter counts no retry of a checkpoint")
	}
	return errors.Join(oneOf("retried", retryClasses, e.Retried...), oneOf("failure", failureKinds, e.Failures...))
}

func oneOf(what string, known []string, values ...string) error {
	for _, v := range values {
		if !slices.Contains(known, v) {
			return fmt.Errorf("%s %q is none of %q", what, v, known)
		}
	}
	return nil
}
