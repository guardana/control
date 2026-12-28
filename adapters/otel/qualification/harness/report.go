package main

import (
	"bufio"
	"bytes"
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"os"
	"regexp"
	"slices"
	"strings"
)

// The verdicts of a case. A case that did not run, or whose check could not
// tell, is unknown, never a pass.
const (
	verdictPass    = "pass"
	verdictFail    = "fail"
	verdictUnknown = "unknown"
)

// setup is what a run qualifies and what it does not, as the result states it.
const setup = "the exporter over a real spool, its collector's trust passed through the adapter's client option; no plane ran and no plane's configuration is qualified"

// tlsMode is how the exporter reached the collector.
const tlsMode = "HTTPS on 127.0.0.1, certificates of authorities made for the run, the system's roots not used"

// result is the file a run leaves: what was qualified, against which case set
// and tree, under which settings, and each case's verdict.
type result struct {
	Upstream upstream `json:"upstream"`
	// Ran is the digests of the asset the collector was unpacked from and of
	// the binary that ran, taken from the run's copies and not from
	// upstream.txt.
	Ran             digests      `json:"ran"`
	Cases           string       `json:"cases"`
	CasesDigest     string       `json:"cases_digest"`
	Collector       string       `json:"collector_config"`
	CollectorDigest string       `json:"collector_config_digest"`
	Tree            string       `json:"tree"`
	Setup           string       `json:"setup"`
	TLS             string       `json:"tls"`
	OS              string       `json:"os"`
	Go              string       `json:"go"`
	Date            string       `json:"date"`
	Results         []caseResult `json:"results"`
}

type digests struct {
	AssetSHA256  string `json:"asset_sha256"`
	BinarySHA256 string `json:"binary_sha256"`
}

type caseResult struct {
	ID       string    `json:"id"`
	Exporter string    `json:"exporter"`
	Expected expected  `json:"expected"`
	Observed *observed `json:"observed"`
	Verdict  string    `json:"verdict"`
	// Why is one sentence for each way the case missed what it expects, or
	// why it is unknown.
	Why []string `json:"why,omitempty"`
}

type expected struct {
	Steps       []expect `json:"steps"`
	Stored      []int    `json:"stored"`
	MayRepeat   bool     `json:"may_repeat"`
	Quarantined []int    `json:"quarantined"`
}

func (c qualCase) expected() expected {
	e := expected{Stored: c.Stored, MayRepeat: c.MayRepeat, Quarantined: c.Quarantined}
	for _, s := range c.Steps {
		e.Steps = append(e.Steps, s.Expect)
	}
	return e
}

// upstream is upstream.txt: every key once, none other.
type upstream struct {
	Name         string `json:"name"`
	Source       string `json:"source"`
	Version      string `json:"version"`
	Commit       string `json:"commit"`
	Licence      string `json:"licence"`
	Asset        string `json:"asset"`
	AssetSHA256  string `json:"asset_sha256"`
	BinarySHA256 string `json:"binary_sha256"`
}

var (
	sha256Hex = regexp.MustCompile(`^[0-9a-f]{64}$`)
	treeHex   = regexp.MustCompile(`^[0-9a-f]{40}$`)
)

func readUpstream(raw []byte) (upstream, error) {
	var u upstream
	fields := map[string]*string{
		"name": &u.Name, "source": &u.Source, "version": &u.Version, "commit": &u.Commit, "licence": &u.Licence,
		"asset": &u.Asset, "asset_sha256": &u.AssetSHA256, "binary_sha256": &u.BinarySHA256,
	}
	seen := map[string]bool{}
	sc := bufio.NewScanner(bytes.NewReader(raw))
	for sc.Scan() {
		key, value, ok := strings.Cut(sc.Text(), "=")
		field, known := fields[key]
		if !ok || !known || seen[key] {
			return u, fmt.Errorf("upstream.txt: line %q is not one known key=value, once", sc.Text())
		}
		if value == "" {
			return u, fmt.Errorf("upstream.txt: %s is empty", key)
		}
		seen[key] = true
		*field = value
	}
	if err := sc.Err(); err != nil {
		return u, fmt.Errorf("upstream.txt: %w", err)
	}
	for _, key := range slices.Sorted(maps.Keys(fields)) {
		if !seen[key] {
			return u, fmt.Errorf("upstream.txt: names no %s", key)
		}
	}
	if err := (digests{u.AssetSHA256, u.BinarySHA256}).check(); err != nil {
		return u, fmt.Errorf("upstream.txt: %w", err)
	}
	return u, nil
}

// check refuses digests one of which is no sha256, naming it.
func (d digests) check() error {
	for _, f := range []struct{ key, value string }{{"asset_sha256", d.AssetSHA256}, {"binary_sha256", d.BinarySHA256}} {
		if !sha256Hex.MatchString(f.value) {
			return fmt.Errorf("%s %q is not a sha256 of 64 lowercase hex digits", f.key, f.value)
		}
	}
	return nil
}

// hashRan hashes the asset and the binary the run used and refuses either
// where it is not the one u pins.
func hashRan(asset, binary string, u upstream) (digests, error) {
	var d digests
	for _, f := range []struct {
		what, path, pinned string
		got                *string
	}{{"asset", asset, u.AssetSHA256, &d.AssetSHA256}, {"collector", binary, u.BinarySHA256, &d.BinarySHA256}} {
		sum, err := hashFile(f.path)
		if err != nil {
			return d, err
		}
		if sum != f.pinned {
			return d, fmt.Errorf("the %s that ran has sha256 %s, not the pinned %s", f.what, sum, f.pinned)
		}
		*f.got = sum
	}
	return d, nil
}

// createResult writes text to a file of its own making at path: anything there
// already, a link that leads nowhere included, is an error and stays as it is.
func createResult(path string, text []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644) //nolint:gosec // G302, G304: a tracked result file the operator names
	if err != nil {
		return err
	}
	return fillResult(f, text)
}

// fillResult writes text to f and closes it. Where that fails it removes f, and
// only f: another file may stand at the path by then.
func fillResult(f *os.File, text []byte) error {
	own, err := f.Stat()
	if err == nil {
		_, err = f.Write(text)
	}
	if err == nil {
		err = f.Sync()
	}
	err = errors.Join(err, f.Close())
	if err == nil {
		return nil
	}
	if at, statErr := os.Lstat(f.Name()); own != nil && statErr == nil && os.SameFile(own, at) {
		return errors.Join(err, os.Remove(f.Name()))
	}
	return err
}

// judge compares what one case expects with what it saw, and says why where
// they differ or cannot be compared.
func judge(c qualCase, o *observed) (string, []string) {
	switch {
	case o == nil:
		return verdictUnknown, []string{"the case was not observed"}
	case o.NotRun != "":
		return verdictUnknown, []string{o.NotRun}
	case len(o.Steps) != len(c.Steps):
		return verdictUnknown, []string{fmt.Sprintf("%d of the case's %d steps were observed", len(o.Steps), len(c.Steps))}
	}
	var why []string
	for i, s := range c.Steps {
		for _, text := range missed(s.Expect, o.Steps[i]) {
			why = append(why, fmt.Sprintf("step %d: %s", i+1, text))
		}
	}
	stored := o.Stored
	if c.MayRepeat {
		stored = distinct(stored)
	}
	if !sameNumbers(c.Stored, stored) {
		why = append(why, fmt.Sprintf("the collector stored records %v, want %v", o.Stored, c.Stored))
	}
	if !sameNumbers(c.Quarantined, o.Quarantined) {
		why = append(why, fmt.Sprintf("the quarantine holds records %v, want %v", o.Quarantined, c.Quarantined))
	}
	why = append(why, o.Strangers...)
	if o.ExporterError != "" {
		why = append(why, "the exporter: "+o.ExporterError)
	}
	if len(why) > 0 {
		return verdictFail, why
	}
	return verdictPass, nil
}

// sameNumbers compares two lists of record numbers whatever their order.
func sameNumbers(a, b []int) bool {
	return slices.Equal(slices.Sorted(slices.Values(a)), slices.Sorted(slices.Values(b)))
}

// missed is each way s is not what e expects.
func missed(e expect, s observedStep) []string {
	var out []string
	if s.Acknowledged != e.Acknowledged {
		out = append(out, fmt.Sprintf("%d records acknowledged, want %d", s.Acknowledged, e.Acknowledged))
	}
	if s.Refused != e.Refused {
		out = append(out, fmt.Sprintf("%d requests refused, want %d", s.Refused, e.Refused))
	}
	var retries uint64
	for _, class := range slices.Sorted(maps.Keys(s.Retried)) {
		retries += s.Retried[class]
		if e.Retried != nil && !slices.Contains(e.Retried, class) {
			out = append(out, fmt.Sprintf("%d requests sent again as %q, want only %q", s.Retried[class], class, e.Retried))
		}
	}
	if retries < e.MinRetries {
		out = append(out, fmt.Sprintf("%d requests sent again, want at least %d", retries, e.MinRetries))
	}
	return append(out, missedExchanges(e, s.Exchanges)...)
}

// missedExchanges compares the distinct statuses and failures of exchanges
// with those e names.
func missedExchanges(e expect, exchanges []exchange) []string {
	statuses, failures := []int{}, []string{}
	for _, x := range exchanges {
		if x.Failure != "" {
			failures = append(failures, x.Failure)
		} else {
			statuses = append(statuses, x.Status)
		}
	}
	var out []string
	if statuses = distinct(statuses); e.Statuses != nil && !slices.Equal(distinct(e.Statuses), statuses) {
		out = append(out, fmt.Sprintf("the collector answered %v, want %v", statuses, e.Statuses))
	}
	if failures = distinct(failures); e.Failures != nil && !slices.Equal(distinct(e.Failures), failures) {
		out = append(out, fmt.Sprintf("requests failed as %q, want %q", failures, e.Failures))
	}
	return out
}

// distinct is values sorted, each once.
func distinct[T cmp.Ordered](values []T) []T {
	return slices.Compact(slices.Sorted(slices.Values(values)))
}

// report judges every case of set against the observations and returns the
// result with its exit status: 0 every case passed, 1 one failed, 3 none
// failed and some are unknown. Two observations of one case, or one of a case
// the set lacks, is the harness's error.
func report(set *caseSet, raw []byte, observations []observation, meta result) (result, int, error) {
	byID := map[string]*observed{}
	for i := range observations {
		o := &observations[i]
		if byID[o.ID] != nil {
			return meta, 2, fmt.Errorf("case %s observed twice", o.ID)
		}
		byID[o.ID] = &o.Observed
	}
	sum := sha256.Sum256(raw)
	meta.CasesDigest, meta.Setup, meta.TLS = hex.EncodeToString(sum[:]), setup, tlsMode
	if !treeHex.MatchString(meta.Tree) {
		return meta, 2, fmt.Errorf("tree %q is not a commit of 40 lowercase hex digits", meta.Tree)
	}
	if err := meta.Ran.check(); err != nil {
		return meta, 2, fmt.Errorf("what ran: %w", err)
	}
	status := 0
	for _, c := range set.Cases {
		r := caseResult{ID: c.ID, Exporter: c.Exporter, Expected: c.expected(), Observed: byID[c.ID]}
		delete(byID, c.ID)
		r.Verdict, r.Why = judge(c, r.Observed)
		switch {
		case r.Verdict == verdictFail:
			status = 1
		case r.Verdict == verdictUnknown && status == 0:
			status = 3
		}
		meta.Results = append(meta.Results, r)
	}
	for id := range byID {
		return meta, 2, fmt.Errorf("an observation of %s, which the case set lacks", id)
	}
	return meta, status, nil
}
