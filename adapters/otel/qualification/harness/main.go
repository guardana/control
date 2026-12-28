// Command harness is the Go half of the OTLP exporter's qualification: run
// starts the collector for each case, drives the exporter over a real spool
// into it and writes down what each saw, and report judges that into the
// result file. It exits 2 when it cannot do what it was asked; report exits 0,
// 1 or 3 by the verdicts.
package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"runtime"
	"syscall"
	"time"
)

func main() {
	os.Exit(notified(os.Args[1:], os.Stdout, os.Stderr))
}

// notified is run until a signal ends it or the script that started it is gone,
// so a run that is stopped takes its collector with it.
func notified(args []string, stdout, stderr io.Writer) int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()
	go orphaned(ctx, os.Getppid(), stop)
	return run(ctx, args, stdout, stderr)
}

// orphaned calls end once parent, the process that started this one, is gone.
// The caller reads parent: read here, it could be whoever took this process in
// after its own parent ended.
func orphaned(ctx context.Context, parent int, end func()) {
	for os.Getppid() == parent {
		select {
		case <-ctx.Done():
			return
		case <-time.After(200 * time.Millisecond):
		}
	}
	end()
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	commands := map[string]func(context.Context, []string, io.Writer) (int, error){"run": cmdRun, "report": cmdReport}
	if len(args) == 0 || commands[args[0]] == nil {
		_, _ = fmt.Fprintln(stderr, "harness: run|report")
		return 2
	}
	status, err := commands[args[0]](ctx, args[1:], stdout)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "harness %s: %v\n", args[0], err)
		return 2
	}
	return status
}

// parse parses args into fs, which holds string flags alone, and refuses a
// positional argument or a flag left empty.
func parse(fs *flag.FlagSet, args []string) error {
	fs.SetOutput(io.Discard)
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return fmt.Errorf("unexpected argument %q", fs.Arg(0))
	}
	var err error
	fs.VisitAll(func(f *flag.Flag) {
		if f.Value.String() == "" {
			err = errors.Join(err, fmt.Errorf("-%s is empty", f.Name))
		}
	})
	return err
}

// heldFile is a file one flag names, and the sha256 another says its bytes
// have. The script takes the digest while the file is known to be the commit's.
type heldFile struct{ path, sha256 *string }

func heldFlag(fs *flag.FlagSet, name, usage string) heldFile {
	return heldFile{fs.String(name, "", usage), fs.String(name+"-sha256", "", "the sha256 of "+usage)}
}

// read reads the file once and refuses other bytes than those held.
func (h heldFile) read() ([]byte, error) {
	raw, err := os.ReadFile(*h.path)
	if err != nil {
		return nil, err
	}
	if sum := sha256.Sum256(raw); hex.EncodeToString(sum[:]) != *h.sha256 {
		return nil, fmt.Errorf("%s has sha256 %x, not the %s it was held by", *h.path, sum, *h.sha256)
	}
	return raw, nil
}

// readSet reads the case set, its bytes and the pinned upstream.
func readSet(cases, upstreamFile heldFile) (*caseSet, []byte, upstream, error) {
	raw, err := cases.read()
	if err != nil {
		return nil, nil, upstream{}, err
	}
	set, err := loadCases(raw)
	if err != nil {
		return nil, nil, upstream{}, err
	}
	pins, err := upstreamFile.read()
	if err != nil {
		return nil, nil, upstream{}, err
	}
	u, err := readUpstream(pins)
	return set, raw, u, err
}

func cmdRun(ctx context.Context, args []string, stdout io.Writer) (int, error) {
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	cases := heldFlag(fs, "cases", "cases.json")
	upstreamFile := heldFlag(fs, "upstream", "upstream.txt")
	template := heldFlag(fs, "template", "collector.yaml.tmpl")
	binary := fs.String("collector", "", "the collector's binary")
	work := fs.String("work", "", "an empty directory for the run's files")
	out := fs.String("out", "", "where the observations go")
	if err := parse(fs, args); err != nil {
		return 2, err
	}
	set, _, u, err := readSet(cases, upstreamFile)
	if err != nil {
		return 2, err
	}
	text, err := template.read()
	if err != nil {
		return 2, err
	}
	r, err := newRunner(set, *binary, u.BinarySHA256, string(text), *work)
	if err != nil {
		return 2, err
	}
	seen, err := r.runCases(ctx)
	if err != nil {
		return 2, err
	}
	if err := writeObservations(*out, seen); err != nil {
		return 2, err
	}
	_, err = fmt.Fprintf(stdout, "%d cases observed\n", len(seen))
	return 0, err
}

func cmdReport(_ context.Context, args []string, stdout io.Writer) (int, error) {
	fs := flag.NewFlagSet("report", flag.ContinueOnError)
	cases := heldFlag(fs, "cases", "cases.json")
	casesName := fs.String("cases-name", "", "the case set's path as the result names it")
	template := heldFlag(fs, "template", "collector.yaml.tmpl")
	templateName := fs.String("template-name", "", "the template's path as the result names it")
	observations := fs.String("observed", "", "the observations")
	upstreamFile := heldFlag(fs, "upstream", "upstream.txt")
	asset := fs.String("asset", "", "the asset the collector was unpacked from")
	binary := fs.String("collector", "", "the collector's binary that ran")
	tree := fs.String("tree", "", "the tree's commit")
	osName := fs.String("os", "", "the system")
	out := fs.String("out", "", "the result file")
	if err := parse(fs, args); err != nil {
		return 2, err
	}
	set, raw, u, err := readSet(cases, upstreamFile)
	if err != nil {
		return 2, err
	}
	ran, err := hashRan(*asset, *binary, u)
	if err != nil {
		return 2, err
	}
	if _, err := template.read(); err != nil {
		return 2, err
	}
	seen, err := readObservations(*observations)
	if err != nil {
		return 2, err
	}
	meta := result{Upstream: u, Ran: ran, Cases: *casesName, Collector: *templateName, CollectorDigest: *template.sha256, Tree: *tree,
		OS: *osName, Go: runtime.Version(), Date: time.Now().UTC().Format(time.RFC3339)}
	res, status, err := report(set, raw, seen, meta)
	if err != nil {
		return 2, err
	}
	text, err := json.MarshalIndent(res, "", "  ")
	if err != nil {
		return 2, err
	}
	// Printed first: after a failure here no result may be left.
	if err := printResult(stdout, res); err != nil {
		return 2, err
	}
	if err := createResult(*out, append(text, '\n')); err != nil {
		return 2, err
	}
	return status, nil
}

// printResult writes one line for each case and one for each reason it did not
// pass.
func printResult(stdout io.Writer, res result) error {
	for _, r := range res.Results {
		if _, err := fmt.Fprintf(stdout, "%-30s %s\n", r.ID, r.Verdict); err != nil {
			return err
		}
		for _, why := range r.Why {
			if _, err := fmt.Fprintf(stdout, "  %s\n", why); err != nil {
				return err
			}
		}
	}
	return nil
}

func writeObservations(path string, seen []observation) error {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	for _, o := range seen {
		if err := enc.Encode(o); err != nil {
			return err
		}
	}
	return os.WriteFile(path, b.Bytes(), 0o600)
}

func readObservations(path string) ([]observation, error) {
	raw, err := os.ReadFile(path) //nolint:gosec // G304: a file of this run's work directory
	if err != nil {
		return nil, err
	}
	var out []observation
	for i, line := range bytes.Split(raw, []byte("\n")) {
		if len(line) == 0 {
			continue
		}
		var o observation
		if err := decodeOne(line, &o); err != nil {
			return nil, fmt.Errorf("%s line %d: %w", path, i+1, err)
		}
		if o.ID == "" {
			return nil, fmt.Errorf("%s line %d: an observation without an id", path, i+1)
		}
		out = append(out, o)
	}
	return out, nil
}
