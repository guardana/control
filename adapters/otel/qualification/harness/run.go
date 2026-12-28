package main

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/guardana/control/internal/brand"
	"github.com/guardana/control/internal/spool"
)

// observation is what one case saw. NotRun says why a case has no verdict; the
// facts beside it are then what was seen before that.
type observation struct {
	ID       string   `json:"id"`
	Observed observed `json:"observed"`
}

type observed struct {
	NotRun string         `json:"not_run,omitempty"`
	Steps  []observedStep `json:"steps"`
	// Stored and Quarantined number the lines in the order they lie in the
	// collector's files and in the spool's quarantine; a line that is there
	// twice is named twice. Repeated counts those of Stored past the first.
	Stored      []int `json:"stored"`
	Repeated    int   `json:"repeated"`
	Quarantined []int `json:"quarantined"`
	// Strangers are records that equal no line of the spool in body and
	// attributes, one sentence each.
	Strangers []string `json:"strangers,omitempty"`
	// ExporterError is why a run of the exporter ended before it was told to.
	ExporterError string `json:"exporter_error,omitempty"`
}

type observedStep struct {
	Acknowledged uint64            `json:"acknowledged"`
	Refused      uint64            `json:"refused"`
	Retried      map[string]uint64 `json:"retried"`
	Exchanges    []exchange        `json:"exchanges"`
}

// runner holds what every case of a run shares: the collector's binary and its
// pinned digest, the run's own authorities and the token a collector asks for.
type runner struct {
	set      *caseSet
	binary   string
	pinned   string
	template string
	work     string
	token    string
	trusted  authority
	stranger authority
}

func newRunner(set *caseSet, binary, pinned, template, work string) (*runner, error) {
	r := &runner{set: set, binary: binary, pinned: pinned, template: template, work: work}
	secret := make([]byte, 32)
	_, err := rand.Read(secret)
	if err != nil {
		return nil, err
	}
	r.token = hex.EncodeToString(secret)
	if r.trusted, err = newAuthority("qualification authority"); err != nil {
		return nil, err
	}
	r.stranger, err = newAuthority("qualification stranger")
	return r, err
}

// exporterTrust is what the exporter's client trusts, and either what the
// harness's own first look at a collector does.
func (r *runner) exporterTrust() *tls.Config {
	return &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: pool(r.trusted)}
}

func (r *runner) either() *tls.Config {
	return &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: pool(r.trusted, r.stranger)}
}

// runCases runs every case, one after another. A case that could not be run
// to its end says so in its observation and stops no other; only the end of
// ctx and a collector that cannot be started at all stop the run.
func (r *runner) runCases(ctx context.Context) ([]observation, error) {
	out := make([]observation, 0, len(r.set.Cases))
	for _, c := range r.set.Cases {
		o := observation{ID: c.ID}
		if err := r.runCase(ctx, c, &o.Observed); errors.Is(err, errCannotStart) {
			return nil, fmt.Errorf("case %s: %w", c.ID, err)
		} else if err != nil {
			o.Observed.NotRun = r.scrub(err.Error())
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, nil
}

// scrub takes the run's own directory and the product's names out of a
// message: the result file is tracked, and the names reach tracked files only
// through the brand package.
func (r *runner) scrub(text string) string {
	return strings.NewReplacer(r.work, "<work>", r.token, "<token>", brand.CLI, "<slug>", brand.OTelNamespace, "<namespace>").Replace(text)
}

// maxFirstStarts bounds the ports a case's first collector is tried on.
const maxFirstStarts = 3

// caseRun is one case under way.
type caseRun struct {
	r         *runner
	c         qualCase
	dir       string
	endpoint  string
	collector *collector
	outputs   []string
	starts    int
	source    *source
	exporter  *exporterRun
	// ended is why runs of the exporter ended before they were told to.
	ended      []string
	recorder   *recorder
	credential bool
}

func (r *runner) runCase(ctx context.Context, c qualCase, o *observed) (err error) {
	o.Steps, o.Stored, o.Quarantined = []observedStep{}, []int{}, []int{}
	run := &caseRun{r: r, c: c, dir: filepath.Join(r.work, c.ID), recorder: newRecorder(r.exporterTrust())}
	if err := os.Mkdir(run.dir, 0o700); err != nil {
		return err
	}
	if run.endpoint, err = freePort(); err != nil {
		return err
	}
	if run.source, err = openSource(c.Records, run.dir); err != nil {
		return err
	}
	defer func() { err = errors.Join(err, run.abandon()) }()
	for i, s := range c.Steps {
		seen, err := run.step(ctx, s)
		if err != nil {
			return fmt.Errorf("step %d: %w", i+1, err)
		}
		o.Steps = append(o.Steps, seen)
	}
	// The exporter ends first, so nothing is on its way as the collector stops.
	run.stopExporter()
	o.ExporterError = r.scrub(strings.Join(run.ended, "; "))
	if err := run.stopCollector(); err != nil {
		return err
	}
	return run.read(o)
}

// abandon ends what a case that failed left running.
func (run *caseRun) abandon() error {
	run.stopExporter()
	if run.collector != nil {
		run.collector.kill()
		run.collector = nil
	}
	return run.source.close()
}

// step sets the collector up as s says, appends its records, and waits until
// the exporter did what s expects, or the step's time is up. It returns what
// was seen either way.
func (run *caseRun) step(ctx context.Context, s step) (observedStep, error) {
	if s.Stop || s.Collector != nil {
		if err := run.stopCollector(); err != nil {
			return observedStep{}, err
		}
	}
	if s.Collector != nil {
		if err := run.startCollector(ctx, *s.Collector); err != nil {
			return observedStep{}, err
		}
	}
	for _, pad := range s.Append {
		if err := run.source.append(ctx, pad); err != nil {
			return observedStep{}, err
		}
	}
	if err := run.ensureExporter(s.Credential); err != nil {
		return observedStep{}, err
	}
	return run.watch(ctx, s.Expect)
}

// ensureExporter leaves an exporter running that sends the credential or does
// not: the one there is, or a new one over the same spool.
func (run *caseRun) ensureExporter(credential bool) error {
	if run.exporter != nil && credential == run.credential {
		return nil
	}
	run.stopExporter()
	// What the last exporter still sent after its step belongs to no step.
	run.recorder.take()
	return run.startExporter(credential)
}

// startCollector starts the case's collector. Another program can take the port
// before the collector does, so a first one that exits before it answers is
// tried again on another port; a later one has to come back where the exporter
// looks for it.
func (run *caseRun) startCollector(ctx context.Context, s collectorSettings) error {
	for {
		run.starts++
		dir := filepath.Join(run.dir, fmt.Sprintf("collector-%d", run.starts))
		c, err := run.r.startCollector(ctx, dir, run.endpoint, s)
		if err == nil {
			run.collector, run.outputs = c, append(run.outputs, c.output)
			return nil
		}
		if !errors.Is(err, errNeverAnswered) || run.exporter != nil || run.starts >= maxFirstStarts {
			return err
		}
		if run.endpoint, err = freePort(); err != nil {
			return err
		}
	}
}

func (run *caseRun) startExporter(credential bool) error {
	headers := map[string]string{}
	if credential {
		headers["Authorization"] = "Bearer " + run.r.token
	}
	e, err := run.source.export(run.r.set, run.c.MaxBatch, "https://"+run.endpoint+"/v1/logs", headers, run.recorder)
	if err != nil {
		return err
	}
	run.exporter, run.credential = e, credential
	return nil
}

// watch waits until the counters reach what e names or the step's time is up,
// and returns what they moved by. It gives no verdict: a step whose time was up
// shows it in what it counted.
func (run *caseRun) watch(ctx context.Context, e expect) (observedStep, error) {
	deadline := time.NewTimer(run.r.set.StepTimeout.of())
	defer deadline.Stop()
	for {
		now := run.exporter.stats()
		if now.since(run.exporter.before).reached(e) {
			return run.seen(now), nil
		}
		select {
		case <-ctx.Done():
			return observedStep{}, ctx.Err()
		case <-run.exporter.done:
			return run.seen(run.exporter.stats()), nil
		case <-deadline.C:
			return run.seen(run.exporter.stats()), nil
		case <-time.After(10 * time.Millisecond):
		}
	}
}

func (run *caseRun) seen(now counters) observedStep {
	moved := now.since(run.exporter.before)
	run.exporter.before = now
	return observedStep{Acknowledged: moved.acknowledged, Refused: moved.refused, Retried: moved.retried, Exchanges: run.recorder.take()}
}

// stopExporter ends the exporter's run and keeps why it had ended by itself,
// where it had.
func (run *caseRun) stopExporter() {
	if run.exporter == nil {
		return
	}
	if err := run.exporter.stop(); err != nil {
		run.ended = append(run.ended, err.Error())
	}
	run.exporter = nil
}

func (run *caseRun) stopCollector() error {
	if run.collector == nil {
		return nil
	}
	c := run.collector
	run.collector = nil
	return c.stop()
}

// read compares what the collector's files and the quarantine hold with the
// lines the spool held.
func (run *caseRun) read(o *observed) error {
	var stored []storedRecord
	for _, path := range run.outputs {
		records, err := readStored(path)
		if err != nil {
			return err
		}
		stored = append(stored, records...)
	}
	lines := run.source.lines()
	numbers, strangers, err := matchStored(run.c.Records, lines, stored)
	if err != nil {
		return err
	}
	quarantine := filepath.Join(run.dir, "quarantine.jsonl")
	if err := run.source.close(); err != nil {
		return err
	}
	if _, err := spool.Drain(run.source.dir, quarantine); err != nil {
		return err
	}
	held, others, err := matchQuarantined(lines, quarantine)
	if err != nil {
		return err
	}
	o.Stored, o.Quarantined, o.Strangers = numbers, held, append(strangers, others...)
	once := map[int]bool{}
	for _, n := range numbers {
		if once[n] {
			o.Repeated++
		}
		once[n] = true
	}
	return nil
}
