package formatseeds

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"slices"
	"strings"
	"testing"

	"github.com/guardana/control/internal/brand"
)

// reading is what reads some of a format's fixture files.
type reading struct {
	// files is a pattern path.Match takes, under the format's directory; ""
	// is every file.
	files string
	// reader is the function a fuzz target hands the files to: its package's
	// directory, then its name.
	reader string
	// untargeted says no fuzz target calls reader. It is refused once one
	// does, so the files are seeded then.
	untargeted bool
	// beside names, in place of a reader, the format the files are of: they
	// stand here because this one is not read without them.
	beside string
}

// readings is who reads each format's fixtures. The files of a reader with a
// target are every one seeds of a target that calls it.
var readings = map[string][]reading{
	"agent-client-mcp-configuration-imported": {
		{reader: "internal/mcpsetup.ParseDocument"},
	},
	"approval-answer":     {{reader: "internal/approvals.ReadAnswer"}},
	"approvals-directory": {{reader: "internal/approvals.readMarker", untargeted: true}},
	"attempt-manifest":    {{reader: "internal/attempts.ReadManifest"}},
	"checkpoint-anchor":   {{reader: "internal/checkpointfile.ReadAnchor"}},
	// An anchor holds envelopes, so its reader's target starts from them too.
	"checkpoint-envelope": {
		{reader: "internal/checkpointfile.ParseEnvelope"},
		{reader: "internal/checkpointfile.ReadAnchor"},
	},
	"checkpoint-export":   {{reader: "internal/checkpointfile.ReadExport", untargeted: true}},
	"checkpoint-key-file": {{reader: "internal/checkpointkey.ParseSeed", untargeted: true}},
	"configuration-file":  {{reader: "internal/gatewayconfig.parseYAML"}},
	"coverage-inventory":  {{reader: "internal/coverage.ReadInventory"}},
	"coverage-lines":      {{reader: "internal/coverage.ReadJSONLines", untargeted: true}},
	"detector-descriptor": {{reader: "internal/detector.ReadDescriptor", untargeted: true}},
	"egress-access-log-imported": {
		{files: "*/input.jsonl", reader: "internal/ingest/egresslog.Import"},
		{files: "*/descriptor.json", beside: "source-descriptor"},
	},
	"evidence-export": {{reader: "internal/coverage.ReadExport"}},
	"evidence-spool-frames": {
		{reader: "internal/spool.scan"},
		{reader: "internal/spool.readRecord"},
	},
	"finding-records-and-log": {{reader: "internal/findinglog.readCommitted"}},
	"finding-review":          {{reader: "internal/reviewlog/review.ParseLine", untargeted: true}},
	"floor-directories": {
		{files: "*/plane/*.floor.json", reader: "internal/policystate.decodeFloorFile"},
		{files: "*/plane/floors.meta", reader: "internal/policystate.decodeMarker"},
		{files: "*/signer/*.floor.json", reader: "internal/policystate.decodeFloorFile"},
		{files: "*/signer/floors.meta", reader: "internal/policystate.decodeMarker"},
		{files: "*/authority/*.authority.json", reader: "internal/policystate.decodeAuthorityFile"},
		{files: "*/authority/authority.meta", reader: "internal/policystate.decodeAuthorityMarker"},
		{files: "*/route/*.route.json", reader: "internal/policystate.decodeRouteFile"},
		{files: "*/route/routes.meta", reader: "internal/policystate.decodeRouteMarker"},
		{files: "*/checkpoint/checkpoint.floor.json", reader: "internal/policystate.decodeCheckpointFile"},
		{files: "*/checkpoint/checkpoint.meta", reader: "internal/policystate.decodeCheckpointMarker"},
		{files: "*/detector/detector.floor.json", reader: "internal/policystate.decodeDetectorFile"},
		{files: "*/detector/detector.meta", reader: "internal/policystate.decodeDetectorMarker"},
		{files: "*/pause/pause.floor.json", reader: "internal/policystate.decodePauseFile"},
		{files: "*/pause/pause.meta", reader: "internal/policystate.decodePauseMarker"},
		{files: "*/stops/stops.floor.json", reader: "internal/policystate.decodeStopsFile"},
		{files: "*/stops/stops.meta", reader: "internal/policystate.decodeStopsMarker"},
	},
	"freshness-statement": {
		{reader: "internal/policykey.ParseStatement"},
		{reader: "internal/policy.VerifyStatement"},
	},
	"health-answer": {{reader: "internal/healthanswer.Parse"}},
	"hold-journal": {
		{files: "*/*.hold", reader: "internal/holdjournal.decodeEntry"},
		{files: "*/journal.meta", reader: "internal/holdjournal.readMarker", untargeted: true},
		{files: "*/ledger/*", beside: "spent-ledger"},
	},
	"hook-bridge-handles": {{reader: "internal/hookbridge.parseEntry"}},
	"hook-profile":        {{reader: "internal/hookbridge.ParseProfile"}},
	"incident-package":    {{reader: "internal/incident.Read", untargeted: true}},
	"incident-preset":     {{reader: "internal/incident.ReadPreset", untargeted: true}},
	"lift": {
		{files: "*/list.jsonl", reader: "internal/reaction.VerifyLift"},
		{files: "*/route.json", beside: "reaction-route"},
		{files: "*/plane.json", reader: "internal/formatcompat.voucherOf", untargeted: true},
	},
	"listener-token-file": {{reader: "internal/listenerauth.Parse"}},
	"mcp-setup-backup":    {{reader: "internal/mcpsetup/change.ReadBackup"}},
	"mcp-setup-inventory": {{reader: "internal/mcpsetup/inventory.Read"}},
	"mcp-setup-plan":      {{reader: "internal/mcpsetup/change.Read"}},
	"mcp-setup-report":    {{reader: "internal/mcpsetup/verify.Read"}},
	"notifier":            {{reader: "internal/notify.ReadNotice", untargeted: true}},
	"notify-state-directory": {
		{files: "*/delivered.jsonl", reader: "internal/notify.parseDelivered"},
		{files: "*/notify-state", reader: "internal/notify.checkMarker", untargeted: true},
		{files: "*/log-first-line.sha256", reader: "internal/notify.readDigest", untargeted: true},
	},
	"observation-records-and-log": {{reader: "internal/observelog.readCommitted"}},
	"opentelemetry-genai-spans-imported": {
		{files: "*/input.jsonl", reader: "internal/ingest/otelgenai.Import"},
		{files: "*/descriptor.json", beside: "source-descriptor"},
	},
	"otlp-logs-request": {
		{reader: "adapters/otel.ReadRequest"},
		{reader: "adapters/otel.ReadRecords", untargeted: true},
	},
	"pause-file":           {{reader: "internal/pause.Parse"}},
	"policy-case-labels":   {{reader: "internal/policycompare.ReadLabels"}},
	"policy-document":      {{reader: "internal/policy/rules.Parse"}},
	"policy-test-case":     {{reader: "cmd/" + brand.CLI + ".readCase", untargeted: true}},
	"private-key-file":     {{reader: "internal/policykey.ParsePrivate"}},
	"procedure":            {{reader: "internal/supervise.ReadProcedure"}},
	"procedure-test-cases": {{reader: "cmd/" + brand.CLI + ".readCasesFile", untargeted: true}},
	"public-key-line":      {{reader: "internal/policykey.ParsePublic", untargeted: true}},
	"reaction-route":       {{reader: "internal/reaction.ParseRoute"}},
	"run-record": {
		{files: "*/*.run.json", reader: "internal/runs.decodeRecord"},
		{files: "*/*.state.json", beside: "runs-directory-marker-and-root-state"},
		{files: "*/runs.meta", beside: "runs-directory-marker-and-root-state"},
	},
	"runs-directory-marker-and-root-state": {
		{files: "*/*.state.json", reader: "internal/runs.decodeState"},
		{files: "*/runs.meta", reader: "internal/runs.readMarker", untargeted: true},
		{files: "*/*.run.json", beside: "run-record"},
	},
	"scenario":              {{reader: "internal/scenario.Read"}},
	"segment-manifest":      {{files: "*/segments.json", reader: "internal/segmentlog.decodeManifest"}},
	"signed-envelope":       {{reader: "internal/policykey.ParseStatement"}},
	"signed-pause-envelope": {{reader: "internal/pause.decodeFile"}},
	"source-descriptor":     {{reader: "internal/ingest.ReadDescriptor"}},
	"spent-ledger": {
		{files: "*/ledger/*.consumed", reader: "internal/holdjournal.decodeMark"},
		{files: "*/ledger/ledger.meta", reader: "internal/holdjournal.readMarker", untargeted: true},
		{files: "*/*.hold", beside: "hold-journal"},
		{files: "*/journal.meta", beside: "hold-journal"},
	},
	"state-backup-manifest": {{reader: "internal/recovery.ParseManifest"}},
	"stop-list": {
		{reader: "internal/reaction.Judge"},
		{files: "read-2.0.jsonl", reader: "internal/reaction.JudgeCarrySource"},
	},
	"trust-roster": {
		{reader: "internal/trust.ParseFile"},
		{reader: "internal/trust.VerifyDocument"},
	},
	"wire-messages": {
		{reader: "internal/evidence.DecodeJSONL"},
		{reader: "internal/trailfile.Read"},
	},
}

// Every fixture file that holds a byte is a seed of a target that calls its
// reader, or its reader is one no target calls; one a target calls has no
// empty file.
func TestEveryFixtureSeedsItsReadersTargetOrSaysWhyNot(t *testing.T) {
	held, err := formats(fixtures(t))
	if err != nil {
		t.Fatal(err)
	}
	src, err := parseTree(os.DirFS(repoRoot(t)), "adapters", "cmd", "internal", "pkg")
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range problems(held, src, readings) {
		t.Error(p)
	}
}

// formats is the files of each directory of the fixture tree, by their path
// in it, and whether each holds a byte.
func formats(fsys fs.FS) (map[string]map[string]bool, error) {
	out := map[string]map[string]bool{}
	err := fs.WalkDir(fsys, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		slug, file, inside := strings.Cut(name, "/")
		if d.IsDir() {
			if name != "." && !inside {
				out[slug] = map[string]bool{}
			}
			return nil
		}
		info, err := d.Info()
		if err == nil && inside {
			out[slug][file] = info.Size() > 0
		}
		return err
	})
	if err == nil && len(out) == 0 {
		err = errors.New("no format has fixtures")
	}
	return out, err
}

// problems is what is wrong between the fixtures held, the targets src seeds
// from them and the readers table names.
func problems(held map[string]map[string]bool, src *source, table map[string][]reading) []string {
	var out []string
	for _, slug := range slices.Sorted(maps.Keys(table)) {
		if held[slug] == nil {
			out = append(out, slug+": a reader is named for a format with no fixtures")
		}
	}
	for _, slug := range slices.Sorted(maps.Keys(held)) {
		rows := table[slug]
		for _, file := range slices.Sorted(maps.Keys(held[slug])) {
			read := slices.ContainsFunc(rows, func(r reading) bool { return matches(r.files, file) })
			if held[slug][file] && !read {
				out = append(out, fmt.Sprintf("%s/%s: no reader is named", slug, file))
			}
		}
		for _, r := range rows {
			for _, p := range rowProblems(slug, r, held[slug], src, table) {
				out = append(out, slug+": "+p)
			}
		}
		for _, s := range src.seeds {
			if s.slug == slug && !slices.ContainsFunc(rows, func(r reading) bool { return src.calls(s.dir, s.target, r.reader) }) {
				out = append(out, fmt.Sprintf("%s: %s.%s adds its fixtures and calls no reader of them", slug, s.dir, s.target))
			}
		}
	}
	return out
}

// rowProblems is what is wrong with one row of slug's readers.
func rowProblems(slug string, r reading, files map[string]bool, src *source, table map[string][]reading) []string {
	var out []string
	if !slices.ContainsFunc(slices.Collect(maps.Keys(files)), func(f string) bool { return matches(r.files, f) }) {
		out = append(out, fmt.Sprintf("no fixture matches %q", r.files))
	}
	if r.beside != "" {
		if table[r.beside] == nil || r.beside == slug {
			out = append(out, fmt.Sprintf("%q is no other format", r.beside))
		}
		return out
	}
	if _, ok := src.declared[r.reader]; !ok {
		return append(out, r.reader+" is not declared")
	}
	if r.untargeted {
		if fuzz := src.targetCalling(r.reader); fuzz != "" {
			out = append(out, fmt.Sprintf("%s calls %s; seed it", fuzz, r.reader))
		}
		return out
	}
	for _, file := range slices.Sorted(maps.Keys(files)) {
		if !matches(r.files, file) {
			continue
		}
		if !files[file] {
			out = append(out, fmt.Sprintf("%s is empty, so it seeds no fuzz target that calls %s", file, r.reader))
		}
		if !src.seeded(slug, file, r.reader) {
			out = append(out, fmt.Sprintf("%s is added by no fuzz target that calls %s", file, r.reader))
		}
	}
	return out
}

// An empty file is refused where a target's reader reads it, and nowhere else.
func TestAnEmptyFixtureIsRefusedOnlyAsATargetsSeed(t *testing.T) {
	src, err := parseTree(plantedSource("fuzz_test.go", seededNotes), "internal")
	if err != nil {
		t.Fatal(err)
	}
	const refused = "notes: read-1.0.json is empty, so it seeds no fuzz target that calls internal/p.readNote"
	for name, c := range map[string]struct {
		row  reading
		held bool
		want []string
	}{
		"a seed that holds a byte":     {reading{reader: "internal/p.readNote"}, true, nil},
		"an empty seed":                {reading{reader: "internal/p.readNote"}, false, []string{refused}},
		"an empty file of no target":   {reading{reader: "internal/p.readMark", untargeted: true}, false, nil},
		"an empty file of another":     {reading{files: "read-1.0.json", beside: "marks"}, false, nil},
		"an empty seed by its own row": {reading{files: "read-*", reader: "internal/p.readNote"}, false, []string{refused}},
	} {
		table := map[string][]reading{"notes": {c.row, {files: "other.json", reader: "internal/p.readNote"}},
			"marks": {{reader: "internal/p.readMark", untargeted: true}}}
		held := map[string]map[string]bool{"notes": {"read-1.0.json": c.held, "other.json": true}, "marks": {"read.txt": true}}
		if got := problems(held, src, table); !slices.Equal(got, c.want) {
			t.Errorf("%s: problems %q, want %q", name, got, c.want)
		}
	}
}

// matches says whether pattern takes file; "" takes every file, and a
// pattern path.Match cannot read takes none.
func matches(pattern, file string) bool {
	ok, err := path.Match(pattern, file)
	return pattern == "" || ok && err == nil
}
