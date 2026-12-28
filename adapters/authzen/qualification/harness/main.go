// Command harness is the Go half of the AuthZEN qualification: qualify.sh
// starts and stops the decision point and the plane, and this asks through
// the adapter's client exactly as the plane does, reads the scenario runner's
// report and judges every case into the result file. It exits 2 when it
// cannot do what it was asked; report exits 0, 1 or 3 by the verdicts.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"runtime"
	"strconv"
	"strings"
	"time"
)

func main() {
	os.Exit(run(context.Background(), os.Args[1:], os.Stdout, os.Stderr))
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		_, _ = fmt.Fprintln(stderr, "harness: ports|wait|load|ask|scenarios|gateway|report")
		return 2
	}
	commands := map[string]func(context.Context, []string, io.Writer) (int, error){
		"ports": cmdPorts, "wait": cmdWait, "load": cmdLoad, "ask": cmdAsk,
		"scenarios": cmdScenarios, "gateway": cmdGateway, "report": cmdReport,
	}
	cmd, ok := commands[args[0]]
	if !ok {
		_, _ = fmt.Fprintf(stderr, "harness: no command %q\n", args[0])
		return 2
	}
	status, err := cmd(ctx, args[1:], stdout)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "harness %s: %v\n", args[0], err)
		return 2
	}
	return status
}

// parse parses args into fs and refuses a positional argument or an empty
// required flag.
func parse(fs *flag.FlagSet, args []string, required ...*string) error {
	fs.SetOutput(io.Discard)
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return fmt.Errorf("unexpected argument %q", fs.Arg(0))
	}
	for _, r := range required {
		if *r == "" {
			return errors.New("a required flag is empty")
		}
	}
	return nil
}

func cmdPorts(_ context.Context, args []string, stdout io.Writer) (int, error) {
	fs := flag.NewFlagSet("ports", flag.ContinueOnError)
	n := fs.Int("n", 1, "how many")
	if err := parse(fs, args); err != nil {
		return 2, err
	}
	if *n < 1 || *n > 16 {
		return 2, fmt.Errorf("-n %d is not 1 to 16", *n)
	}
	ports, err := freePorts(*n)
	if err != nil {
		return 2, err
	}
	words := make([]string, len(ports))
	for i, p := range ports {
		words[i] = strconv.Itoa(p)
	}
	_, err = fmt.Fprintln(stdout, strings.Join(words, " "))
	return 0, err
}

func cmdWait(ctx context.Context, args []string, _ io.Writer) (int, error) {
	fs := flag.NewFlagSet("wait", flag.ContinueOnError)
	url := fs.String("url", "", "what to poll")
	within := fs.Duration("timeout", time.Minute, "how long")
	if err := parse(fs, args, url); err != nil {
		return 2, err
	}
	return 0, waitFor(ctx, *url, *within)
}

func cmdLoad(ctx context.Context, args []string, stdout io.Writer) (int, error) {
	fs := flag.NewFlagSet("load", flag.ContinueOnError)
	directory := fs.String("directory", "", "the directory's REST address")
	data := fs.String("data", "", "the data directory")
	if err := parse(fs, args, directory, data); err != nil {
		return 2, err
	}
	n, err := load(ctx, *directory, *data)
	if err != nil {
		return 2, err
	}
	_, err = fmt.Fprintf(stdout, "%d objects and relations written\n", n)
	return 0, err
}

func cmdAsk(ctx context.Context, args []string, _ io.Writer) (int, error) {
	fs := flag.NewFlagSet("ask", flag.ContinueOnError)
	cases := fs.String("cases", "", "cases.json")
	identifier := fs.String("identifier", "", "the decision point's identifier")
	phase := fs.String("phase", "", "live or stopped")
	out := fs.String("out", "", "where the observations go")
	if err := parse(fs, args, cases, identifier, phase, out); err != nil {
		return 2, err
	}
	if *phase != phaseLive && *phase != phaseStopped {
		return 2, fmt.Errorf("-phase %q is not live or stopped", *phase)
	}
	set, _, err := loadCases(*cases)
	if err != nil {
		return 2, err
	}
	observed, err := ask(ctx, set, *identifier, *phase)
	if err != nil {
		return 2, err
	}
	return 0, writeObservations(*out, observed)
}

func cmdScenarios(_ context.Context, args []string, stdout io.Writer) (int, error) {
	fs := flag.NewFlagSet("scenarios", flag.ContinueOnError)
	cases := fs.String("cases", "", "cases.json")
	dir := fs.String("dir", "", "where the policy and the scenarios go")
	if err := parse(fs, args, cases, dir); err != nil {
		return 2, err
	}
	set, _, err := loadCases(*cases)
	if err != nil {
		return 2, err
	}
	paths, err := writeScenarios(set, *dir)
	if err != nil {
		return 2, err
	}
	for _, p := range paths {
		if _, err := fmt.Fprintln(stdout, p); err != nil {
			return 2, err
		}
	}
	return 0, nil
}

func cmdGateway(_ context.Context, args []string, _ io.Writer) (int, error) {
	fs := flag.NewFlagSet("gateway", flag.ContinueOnError)
	cases := fs.String("cases", "", "cases.json")
	log := fs.String("log", "", "the scenario runner's output")
	out := fs.String("out", "", "where the observations go")
	if err := parse(fs, args, cases, log, out); err != nil {
		return 2, err
	}
	set, _, err := loadCases(*cases)
	if err != nil {
		return 2, err
	}
	text, err := os.ReadFile(*log)
	if err != nil {
		return 2, err
	}
	return 0, writeObservations(*out, gatewayObservations(set, text))
}

func cmdReport(_ context.Context, args []string, stdout io.Writer) (int, error) {
	fs := flag.NewFlagSet("report", flag.ContinueOnError)
	cases := fs.String("cases", "", "cases.json")
	casesName := fs.String("cases-name", "", "the case set's path as the result names it")
	observed := fs.String("observed", "", "comma-separated observation files")
	upstreamFile := fs.String("upstream", "", "upstream.txt")
	ran := fs.String("binaries", "", "the directory of the topazd and topaz that ran")
	tree := fs.String("tree", "", "the tree's commit")
	planeExit := fs.String("plane-exit", "", "how the plane exited, or none when no case ran through one")
	osName := fs.String("os", "", "the system")
	out := fs.String("out", "", "the result file")
	if err := parse(fs, args, cases, casesName, observed, upstreamFile, ran, tree, planeExit, osName, out); err != nil {
		return 2, err
	}
	exited, err := exitStatus(*planeExit)
	if err != nil {
		return 2, err
	}
	set, raw, err := loadCases(*cases)
	if err != nil {
		return 2, err
	}
	u, err := readUpstream(*upstreamFile)
	if err != nil {
		return 2, err
	}
	digests, err := hashBinaries(*ran, u)
	if err != nil {
		return 2, err
	}
	var all []observation
	for _, path := range strings.Split(*observed, ",") {
		o, err := readObservations(path)
		if err != nil {
			return 2, err
		}
		all = append(all, o...)
	}
	meta := result{Upstream: u, Ran: digests, Cases: *casesName, Tree: *tree, OS: *osName, Go: runtime.Version(), PlaneExit: exited,
		Date: time.Now().UTC().Format(time.RFC3339)}
	res, status, err := report(set, raw, all, meta)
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

// printResult writes one line for each case, and one for the plane's exit when
// a plane ran.
func printResult(stdout io.Writer, res result) error {
	for _, r := range res.Results {
		if _, err := fmt.Fprintf(stdout, "%-24s %-8s expected %q, observed %q\n", r.ID, r.Verdict, r.Expected, r.outcome); err != nil {
			return err
		}
	}
	if res.PlaneExit == nil {
		return nil
	}
	_, err := fmt.Fprintf(stdout, "the plane exited %d\n", *res.PlaneExit)
	return err
}

// exitStatus reads -plane-exit: a process's exit status, or nil for none.
func exitStatus(text string) (*int, error) {
	if text == "none" {
		return nil, nil
	}
	n, err := strconv.Atoi(text)
	if err != nil || n < 0 || n > 255 {
		return nil, fmt.Errorf("-plane-exit %q is neither none nor 0 to 255", text)
	}
	return &n, nil
}

func writeObservations(path string, observed []observation) error {
	var b strings.Builder
	for _, o := range observed {
		text, err := json.Marshal(o)
		if err != nil {
			return err
		}
		b.Write(text)
		b.WriteByte('\n')
	}
	return os.WriteFile(path, []byte(b.String()), 0o600)
}
