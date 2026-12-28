package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestLoadCasesRefuses: every check refuses the one change that breaks it.
func TestLoadCasesRefuses(t *testing.T) {
	const good = `{"about": "x", "request_timeout": "1s", "step_timeout": "1s", "backoff": "1s", "max_backoff": "1s", "in_flight": 1, "cases": [` +
		`{"id": "a", "records": "evidence", "max_batch": 1, "stored": [1], "quarantined": [], "exporter": "e", "steps": [` +
		`{"collector": {"certificate": "stranger"}, "append": [0], "expect": {"acknowledged": 1, "retried": ["auth"], "failures": ["timeout"]}}]}]}`
	load := func(text string) error {
		_, err := loadCases([]byte(text))
		return err
	}
	if err := load(good); err != nil {
		t.Fatalf("the good set: %v", err)
	}
	body := good[strings.Index(good, `{"id"`) : len(good)-2]
	for _, c := range []struct{ name, old, new, says string }{
		{"an unknown member", `"stored": [1]`, `"stored": [1], "store": []`, "unknown field"},
		{"another document", `}}]}]}`, `}}]}]}{}`, "more than one document"},
		{"a stray bracket", `}}]}]}`, `}}]}]}]`, "more than one document"},
		{"a wait of nothing", `"step_timeout": "1s"`, `"step_timeout": "0s"`, "not a positive duration"},
		{"no wait", `"step_timeout": "1s", `, ``, "all required"},
		{"no request in flight", `"in_flight": 1`, `"in_flight": 0`, "all required"},
		{"no case", body, ``, "no case"},
		{"a repeated id", body, body + "," + body, "repeated"},
		{"an id no directory may carry", `"id": "a"`, `"id": "../a"`, "malformed"},
		{"another kind of record", `"evidence"`, `"evidences"`, "neither evidence nor checkpoint"},
		{"no batch", `"max_batch": 1`, `"max_batch": 0`, "max_batch"},
		{"no statement", `"exporter": "e"`, `"exporter": ""`, "nothing the exporter must do"},
		{"stored left out", `"stored": [1], `, ``, "both required"},
		{"quarantined left out", `"quarantined": [], `, ``, "both required"},
		{"no collector", `"collector": {"certificate": "stranger"}, `, ``, "starts no collector"},
		{"a collector stopped as it starts", `"append"`, `"stop": true, "append"`, "not both"},
		{"no record", `"append": [0]`, `"append": []`, "appends no record"},
		{"a record nobody appended", `"stored": [1]`, `"stored": [2]`, "record 2 is not one of the 1"},
		{"a record before the first", `"quarantined": []`, `"quarantined": [0]`, "record 0"},
		{"a negative pad", `"append": [0]`, `"append": [-1]`, "padded by -1"},
		{"a padded checkpoint", `"records": "evidence", "max_batch": 1, "stored": [1], "quarantined": [], "exporter": "e", "steps": [{"collector": {"certificate": "stranger"}, "append": [0]`,
			`"records": "checkpoint", "max_batch": 1, "stored": [1], "quarantined": [], "exporter": "e", "steps": [{"collector": {}, "append": [1]`, "padded by 1"},
		{"a checkpoint's retries", `"evidence"`, `"checkpoint"`, "no retry of a checkpoint"},
		{"a step that waits for nothing", `"acknowledged": 1`, `"acknowledged": 0`, "has to wait"},
		{"a negative count", `"acknowledged": 1`, `"acknowledged": 1, "refused": -1`, "cannot unmarshal number -1"},
		{"another class of retry", `["auth"]`, `["authentication"]`, `retried "authentication"`},
		{"another kind of failure", `["timeout"]`, `["late"]`, `failure "late"`},
		{"another certificate", `"stranger"`, `"strange"`, `certificate "strange"`},
	} {
		t.Run(c.name, func(t *testing.T) {
			if strings.Count(good, c.old) != 1 {
				t.Fatalf("%q stands in the good set %d times", c.old, strings.Count(good, c.old))
			}
			if err := load(strings.Replace(good, c.old, c.new, 1)); err == nil || !strings.Contains(err.Error(), c.says) {
				t.Errorf("loaded with %v, want a refusal saying %q", err, c.says)
			}
		})
	}
}

// TestRenderRefusesWhatTheCollectorWouldExpand: a dollar sign in a value is the
// collector's own syntax, so a configuration never carries one.
func TestRenderRefusesWhatTheCollectorWouldExpand(t *testing.T) {
	text, err := os.ReadFile(filepath.Join("..", "collector.yaml.tmpl"))
	if err != nil {
		t.Fatal(err)
	}
	cfg := collectorConfig{Endpoint: "127.0.0.1:1", CertFile: "/c", KeyFile: "/k", Output: "/a dir/\"o\""}
	out, err := render(string(text), cfg)
	if err != nil || !strings.Contains(string(out), `"path": "/a dir/\"o\""`) {
		t.Errorf("rendered %v:\n%s", err, out)
	}
	cfg.Output = "/$HOME/o"
	if out, err := render(string(text), cfg); err == nil {
		t.Errorf("rendered a dollar sign:\n%s", out)
	}
}
