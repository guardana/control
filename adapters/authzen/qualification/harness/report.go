package main

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// The verdicts of a case. A case that did not run, or whose check could not
// tell, is unknown, never a pass.
const (
	verdictPass    = "pass"
	verdictFail    = "fail"
	verdictUnknown = "unknown"
)

// result is the file a run leaves: what was qualified, against which case set
// and tree, under which settings, and each case's verdict.
type result struct {
	Upstream upstream `json:"upstream"`
	// Ran is the digest of each binary the run started, taken from the copy it
	// started and not from upstream.txt.
	Ran         binaries `json:"ran"`
	Cases       string   `json:"cases"`
	CasesDigest string   `json:"cases_digest"`
	Tree        string   `json:"tree"`
	Setup       string   `json:"setup"`
	OS          string   `json:"os"`
	Go          string   `json:"go"`
	Date        string   `json:"date"`
	Timeout     string   `json:"timeout"`
	// PlaneExit is how the plane the gateway cases ran under exited, null when
	// none ran. Any other than 0 fails the run whatever the cases say.
	PlaneExit *int         `json:"plane_exit"`
	Results   []caseResult `json:"results"`
}

type binaries struct {
	TopazdSHA256 string `json:"topazd_sha256"`
	TopazSHA256  string `json:"topaz_sha256"`
}

type caseResult struct {
	ID       string          `json:"id"`
	Phase    string          `json:"phase"`
	Expected string          `json:"expected"`
	Observed json.RawMessage `json:"observed"`
	Verdict  string          `json:"verdict"`
	Kernel   string          `json:"kernel"`

	outcome string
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
	TopazdSHA256 string `json:"topazd_sha256"`
	TopazSHA256  string `json:"topaz_sha256"`
}

var (
	sha256Hex = regexp.MustCompile(`^[0-9a-f]{64}$`)
	treeHex   = regexp.MustCompile(`^[0-9a-f]{40}$`)
)

func readUpstream(path string) (upstream, error) {
	var u upstream
	raw, err := os.ReadFile(path) //nolint:gosec // G304: the qualification's upstream file
	if err != nil {
		return u, err
	}
	fields := map[string]*string{
		"name": &u.Name, "source": &u.Source, "version": &u.Version, "commit": &u.Commit, "licence": &u.Licence,
		"asset": &u.Asset, "asset_sha256": &u.AssetSHA256, "topazd_sha256": &u.TopazdSHA256, "topaz_sha256": &u.TopazSHA256,
	}
	seen := map[string]bool{}
	sc := bufio.NewScanner(bytes.NewReader(raw))
	for sc.Scan() {
		key, value, ok := strings.Cut(sc.Text(), "=")
		field, known := fields[key]
		if !ok || !known || seen[key] || value == "" {
			return u, fmt.Errorf("%s: line %q is not one known key=value, once", path, sc.Text())
		}
		seen[key] = true
		*field = value
	}
	if len(seen) != len(fields) {
		return u, fmt.Errorf("%s: names %d of the %d keys", path, len(seen), len(fields))
	}
	for _, digest := range []string{u.AssetSHA256, u.TopazdSHA256, u.TopazSHA256} {
		if !sha256Hex.MatchString(digest) {
			return u, fmt.Errorf("%s: %q is not a sha256 of 64 lowercase hex digits", path, digest)
		}
	}
	return u, nil
}

// hashBinaries hashes the topazd and topaz of dir and refuses either where it
// is not the one u pins.
func hashBinaries(dir string, u upstream) (binaries, error) {
	var b binaries
	for _, bin := range []struct {
		name, pinned string
		got          *string
	}{{"topazd", u.TopazdSHA256, &b.TopazdSHA256}, {"topaz", u.TopazSHA256, &b.TopazSHA256}} {
		raw, err := os.ReadFile(filepath.Join(dir, bin.name)) //nolint:gosec // G304: the run's copy of a binary
		if err != nil {
			return b, err
		}
		sum := sha256.Sum256(raw)
		*bin.got = hex.EncodeToString(sum[:])
		if *bin.got != bin.pinned {
			return b, fmt.Errorf("the %s that ran has sha256 %s, not the pinned %s", bin.name, *bin.got, bin.pinned)
		}
	}
	return b, nil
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

// decodeObservation reads one observation and refuses one without an id or
// an outcome.
func decodeObservation(line []byte) (observation, error) {
	var o observation
	dec := json.NewDecoder(bytes.NewReader(line))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&o); err != nil {
		return o, err
	}
	if o.ID == "" || o.Observed.Outcome == "" {
		return o, errors.New("an observation without an id or an outcome")
	}
	return o, nil
}

// judge compares one case's expectation with what it saw. A scenario that
// could not run, or metadata that could not be read, is unknown unless that
// is what the case expects.
func judge(c qualCase, o *observation) string {
	switch {
	case o == nil:
		return verdictUnknown
	case o.Observed.Outcome == c.Expected:
		return verdictPass
	case c.Phase == phaseGateway && o.Observed.Outcome == "could not run",
		c.Discovery && o.Observed.Outcome == "unknown":
		return verdictUnknown
	}
	return verdictFail
}

// planeFailed reports whether a plane ran and exited other than 0.
func (r result) planeFailed() bool {
	return r.PlaneExit != nil && *r.PlaneExit != 0
}

// report judges every case of set against the observations and returns the
// result with its exit status: 0 every case passed, 1 one failed or the plane
// did not exit 0, 3 none failed and some are unknown. Two observations of one
// case, or one of a case the set lacks, is the harness's error.
func report(set *caseSet, raw []byte, observed []observation, meta result) (result, int, error) {
	byID := map[string]*observation{}
	for i := range observed {
		o := &observed[i]
		if byID[o.ID] != nil {
			return meta, 2, fmt.Errorf("case %s observed twice", o.ID)
		}
		byID[o.ID] = o
	}
	sum := sha256.Sum256(raw)
	meta.CasesDigest = hex.EncodeToString(sum[:])
	meta.Timeout, meta.Setup = set.Timeout, setup
	if !treeHex.MatchString(meta.Tree) {
		return meta, 2, fmt.Errorf("tree %q is not a commit of 40 lowercase hex digits", meta.Tree)
	}
	status := 0
	if meta.planeFailed() {
		status = 1
	}
	for _, c := range set.Cases {
		o := byID[c.ID]
		delete(byID, c.ID)
		r := caseResult{ID: c.ID, Phase: c.Phase, Expected: c.Expected, Kernel: c.Kernel, Verdict: judge(c, o)}
		r.Observed = json.RawMessage("null")
		if o != nil {
			text, err := json.Marshal(o.Observed)
			if err != nil {
				return meta, 2, err
			}
			r.Observed, r.outcome = text, o.Observed.Outcome
		}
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
