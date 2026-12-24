package main

import (
	"bufio"
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/guardana/control/internal/brand"
)

// writeScenarios lays out the end-to-end policy and one scenario file per
// gateway case, named by the case, and returns the scenario paths in case
// order.
func writeScenarios(set *caseSet, dir string) ([]string, error) {
	if err := os.WriteFile(filepath.Join(dir, "policy.json"), set.GatewayPolicy, 0o600); err != nil {
		return nil, err
	}
	var paths []string
	for _, c := range set.Cases {
		if c.Phase != phaseGateway {
			continue
		}
		path := filepath.Join(dir, c.ID+".json")
		if err := os.WriteFile(path, c.Scenario, 0o600); err != nil {
			return nil, err
		}
		paths = append(paths, path)
	}
	return paths, nil
}

// gatewayObservations reads the scenario runner's report from log. The
// runner starts each line of a scenario with its file name, the case id and
// .json; a case keeps its step lines and the last, which says whether it
// passed, failed or could not run, and not the lines naming local paths. A
// case with no last line has no observation, which judges as unknown.
func gatewayObservations(set *caseSet, log []byte) []observation {
	var out []observation
	for _, c := range set.Cases {
		if c.Phase != phaseGateway {
			continue
		}
		prefix := c.ID + ".json "
		var lines []string
		outcome := ""
		sc := bufio.NewScanner(bytes.NewReader(log))
		for sc.Scan() {
			line := strings.TrimRight(sc.Text(), "\r")
			rest, ok := strings.CutPrefix(line, prefix)
			if !ok {
				continue
			}
			switch {
			case rest == "passed", rest == "failed":
				outcome = rest
			case strings.HasPrefix(rest, "could not run"):
				outcome = "could not run"
			case !strings.HasPrefix(rest, "step["):
				continue
			}
			lines = append(lines, scrub(rest))
		}
		if outcome == "" {
			continue
		}
		o := observation{ID: c.ID}
		o.Observed.Outcome, o.Observed.Lines = outcome, lines
		out = append(out, o)
	}
	return out
}

// scrub replaces the product's names in a line of the runner's, which can
// quote a binary, with placeholders: the result file is tracked, and the
// names reach tracked files only through the brand package.
func scrub(line string) string {
	return strings.NewReplacer(
		brand.Gateway, "<gateway>",
		brand.CLI, "<cli>",
		brand.EnvPrefix, "<ENV_PREFIX>",
		brand.Name, "<product>",
	).Replace(line)
}

// readObservations reads the JSON lines an earlier step wrote.
func readObservations(path string) ([]observation, error) {
	raw, err := os.ReadFile(path) //nolint:gosec // G304: a file of this run's work directory
	if err != nil {
		return nil, err
	}
	var out []observation
	for i, line := range bytes.Split(raw, []byte("\n")) {
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		o, err := decodeObservation(line)
		if err != nil {
			return nil, fmt.Errorf("%s line %d: %w", path, i+1, err)
		}
		out = append(out, o)
	}
	return out, nil
}
