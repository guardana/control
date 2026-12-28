package docscheck

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/guardana/control/internal/brand"
	"github.com/guardana/control/internal/mcpsetup"
	"github.com/guardana/control/internal/mcpsetup/change"
	"github.com/guardana/control/internal/mcpsetup/clients"
	"github.com/guardana/control/internal/mcpsetup/inventory"
	"github.com/guardana/control/internal/mcpsetup/verify"
)

const (
	mcpClientGuide  = "docs/guides/connect-an-existing-mcp-setup.md"
	mcpClientScript = "scripts/check-mcp-client.sh"
	mcpSetupPage    = "docs/reference/mcp-setup.md"
)

// subcommandWord is one word of a command's name, before its first flag,
// path or placeholder.
var subcommandWord = regexp.MustCompile(`^[a-z]+$`)

// guideCommand is one command a code block of the guide runs: the binary,
// its subcommand words and the token after them, so "trail <file>" and
// "trail export" stay two commands, and the flags the line passes.
type guideCommand struct {
	prefix string
	flags  []string
}

// joinedLines is text with each line that ends in a backslash joined to the
// next, as a shell reads it.
func joinedLines(text string) []string {
	var out []string
	var cur strings.Builder
	for _, line := range strings.Split(text, "\n") {
		if rest, ok := strings.CutSuffix(line, `\`); ok {
			cur.WriteString(rest + " ")
			continue
		}
		cur.WriteString(line)
		out = append(out, cur.String())
		cur.Reset()
	}
	return out
}

func isBinary(field string) bool { return field == brand.CLI || field == brand.Gateway }

func flagsOf(fields []string) []string {
	var out []string
	for _, f := range fields {
		if name, ok := strings.CutPrefix(f, "--"); ok && name != "" {
			name, _, _ = strings.Cut(name, "=")
			out = append(out, "--"+name)
		}
	}
	return out
}

// guideCommands is every command a code block of the guide runs through one
// of the product's binaries. A binary named anywhere but at the start of a
// command line, behind a prefix such as sudo, is reported, since this test
// could not hold the script to it.
func guideCommands(t *testing.T, text string) []guideCommand {
	t.Helper()
	var out []guideCommand
	fenced := false
	for _, line := range joinedLines(text) {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
			fenced = !fenced
			continue
		}
		fields := strings.Fields(strings.TrimPrefix(trimmed, "$ "))
		if !fenced || len(fields) == 0 {
			continue
		}
		if !isBinary(fields[0]) {
			if slices.ContainsFunc(fields, isBinary) {
				t.Errorf("%s runs a binary behind a prefix this test cannot follow: %q", mcpClientGuide, trimmed)
			}
			continue
		}
		words := []string{fields[0]}
		for _, f := range fields[1:] {
			words = append(words, f)
			if !subcommandWord.MatchString(f) {
				break
			}
		}
		out = append(out, guideCommand{prefix: strings.Join(words, " "), flags: flagsOf(fields)})
	}
	if len(out) == 0 {
		t.Fatalf("%s holds no command of either binary in a code block", mcpClientGuide)
	}
	return out
}

// scriptLines is the script's lines as a shell reads them, comments left out
// and the binaries under their own names.
func scriptLines(t *testing.T, script string) []string {
	t.Helper()
	names := strings.NewReplacer(`"${control}"`, brand.CLI, `"${gateway}"`, brand.Gateway)
	var lines []string
	for _, line := range joinedLines(script) {
		if !strings.HasPrefix(strings.TrimSpace(line), "#") {
			lines = append(lines, names.Replace(line))
		}
	}
	return lines
}

// runsCommand matches a line that starts with the command, or captures its
// output, with or without the prefix that empties its environment.
func runsCommand(prefix string) *regexp.Regexp {
	return regexp.MustCompile(`(^\s*|\$\()("\$\{clean\[@\]\}" )?` + regexp.QuoteMeta(prefix) + `(\s|\)|$)`)
}

// TestTheMCPClientCheckRunsEveryCommandOfTheGuide: the check that runs the
// guide end to end names each command the guide's code blocks run, with
// every flag the guide passes it, so a step added to the guide, or a flag,
// fails here until the check names it too. It compares text: a command the
// script names but never reaches still passes.
func TestTheMCPClientCheckRunsEveryCommandOfTheGuide(t *testing.T) {
	root := repoRoot(t)
	guide, err := os.ReadFile(filepath.Join(root, mcpClientGuide)) //nolint:gosec // G304: a path this repository names
	if err != nil {
		t.Fatal(err)
	}
	script, err := os.ReadFile(filepath.Join(root, mcpClientScript)) //nolint:gosec // G304: a path this repository names
	if err != nil {
		t.Fatal(err)
	}
	lines := scriptLines(t, string(script))
	for _, command := range guideCommands(t, string(guide)) {
		named := runsCommand(command.prefix)
		if !slices.ContainsFunc(lines, func(line string) bool {
			return named.MatchString(line) && !slices.ContainsFunc(command.flags, func(f string) bool {
				return !slices.Contains(flagsOf(strings.Fields(line)), f)
			})
		}) {
			t.Errorf("%s runs %q with %v, and %s names no such line", mcpClientGuide, command.prefix, command.flags, mcpClientScript)
		}
	}
}

// setupStep is one step of the check's setup part and the line that is it.
type setupStep struct {
	what string
	line *regexp.Regexp
}

// setupSteps is that part in order. Where a step has to fail the check, its
// line holds nothing between the command's own words and what reports it, since
// a list, a pipe or a comment there would hide the command's status.
func setupSteps() []setupStep {
	command := func(words, end string) *regexp.Regexp {
		return regexp.MustCompile(`"\$\{clean\[@\]\}" ` + brand.CLI + ` setup ` + words + ` [^|&;#]*` + end)
	}
	whole := func(line *regexp.Regexp) *regexp.Regexp { return regexp.MustCompile(`^` + line.String()) }
	return []setupStep{
		{"keeps the client's original file", regexp.MustCompile(`^cp "\$\{client_file\}" "\$\{work\}/original\.json"$`)},
		{"takes the client's id from setup discover", regexp.MustCompile(`^found="\$\(` + command("discover", `\)" \|\|\s+die `).String())},
		{"runs setup plan", regexp.MustCompile(`^\s+` + command("plan", `>setup\.plan$`).String())},
		{"stops where setup plan failed", regexp.MustCompile(`^\) \|\| die "setup plan `)},
		{"runs setup apply", whole(command("apply", `\|\|\s+die `))},
		{"reads where the client connects from its file", regexp.MustCompile(`^follow_client_file$`)},
		{"makes the calls", regexp.MustCompile(`^run_cases$`)},
		{"exports the trail", regexp.MustCompile(`^` + brand.Gateway + ` trail export trail >setup\.export \|\|\s+note `)},
		{"requires setup verify to show the calls", whole(command("verify", `\|\|\s+note `))},
		{"requires setup undo to succeed", whole(command("undo", `\|\|\s+note `))},
		{"compares the file with the original", regexp.MustCompile(`^cmp -s "\$\{client_file\}" "\$\{work\}/original\.json" \|\|\s+note `)},
	}
}

// placesOf is the index of each step's line, each after the one before it, up
// to the first step no line is left for.
func placesOf(steps []setupStep, lines []string) []int {
	var places []int
	from := 0
	for _, step := range steps {
		at := slices.IndexFunc(lines[from:], step.line.MatchString)
		if at < 0 {
			return places
		}
		places = append(places, from+at)
		from += at + 1
	}
	return places
}

// TestTheMCPClientCheckSendsItsClientThroughAnAppliedPlan: the check has setup
// change the client's file, reads from that file where its client connects,
// requires setup verify to show the calls, and compares the file with the
// original after setup undo, in this order and whatever the guide says. It
// compares text, as the test above does. The same script with the status of one
// of these steps hidden is refused by that step's name.
func TestTheMCPClientCheckSendsItsClientThroughAnAppliedPlan(t *testing.T) {
	script, err := os.ReadFile(filepath.Join(repoRoot(t), mcpClientScript))
	if err != nil {
		t.Fatal(err)
	}
	steps := setupSteps()
	lines := scriptLines(t, strings.ReplaceAll(string(script), "||\n", "|| "))
	places := placesOf(steps, lines)
	if len(places) < len(steps) {
		step := steps[len(places)]
		t.Fatalf("%s no longer %s in its place: no line matches %s", mcpClientScript, step.what, step.line)
	}
	hidden := 0
	for i, step := range steps {
		line := lines[places[i]]
		for _, mutant := range statusHidden(line) {
			hidden++
			changed := slices.Clone(lines)
			changed[places[i]] = mutant
			if got := len(placesOf(steps, changed)); got != i {
				t.Errorf("the step that %s is not refused as %q: %d steps are found, want %d", step.what, mutant, got, i)
			}
		}
	}
	if hidden == 0 {
		t.Error("no step's status was hidden, so nothing shows that hiding one is refused")
	}
}

// statusHidden is a line that reports its command's failure, written in ways
// that no longer do. A line that reports none has none.
func statusHidden(line string) []string {
	command, report, reports := strings.Cut(line, " || ")
	if !reports {
		return nil
	}
	out := []string{"true || " + line}
	for _, between := range []string{" || true", " && true", "; true", " | cat", " & true", " #"} {
		out = append(out, command+between+" || "+report)
	}
	if inner, ok := strings.CutSuffix(command, `)"`); ok {
		out = append(out, inner+` || true)" || `+report)
	}
	return out
}

// TestTheMCPClientCheckKeepsTheCredentialStepsOfTheGuide: the guide closes the
// plane's directory and exports the collector's credential in every code block
// that runs doctor or the plane, and the check closes the directory, verifies
// its mode and exports the credential, so neither can drop one without failing
// here.
func TestTheMCPClientCheckKeepsTheCredentialStepsOfTheGuide(t *testing.T) {
	root := repoRoot(t)
	guide, err := os.ReadFile(filepath.Join(root, mcpClientGuide)) //nolint:gosec // G304: a path this repository names
	if err != nil {
		t.Fatal(err)
	}
	script, err := os.ReadFile(filepath.Join(root, mcpClientScript)) //nolint:gosec // G304: a path this repository names
	if err != nil {
		t.Fatal(err)
	}
	variable := regexp.QuoteMeta(brand.Env("EXPORT_HEADERS_AUTHORIZATION"))
	exported := regexp.MustCompile(`^export ` + variable + `="Bearer \$\(cat collector\.credential\)"$`)
	if !regexp.MustCompile(`(?m)^chmod 700 ~/files-plane$`).Match(guide) {
		t.Errorf("%s does not close the plane's directory with chmod 700 ~/files-plane", mcpClientGuide)
	}
	if runs := exportedRuns(t, string(guide), exported); runs < 2 {
		t.Errorf("%s runs doctor and the plane %d time(s) in its code blocks, want both", mcpClientGuide, runs)
	}
	for _, line := range []string{
		`(?m)^chmod 700 "\$\{work\}/plane"$`,
		`(?m)^\[\[ -n "\$\(find \. -maxdepth 0 -perm 700\)" \]\] \|\| die `,
		`(?m)^export ` + variable + `$`,
	} {
		if !regexp.MustCompile(line).Match(script) {
			t.Errorf("%s holds no line matching %s", mcpClientScript, line)
		}
	}
}

// exportedRuns counts the doctor and run lines of the guide's code blocks,
// reporting each one its block does not precede with the export.
func exportedRuns(t *testing.T, guide string, exported *regexp.Regexp) int {
	t.Helper()
	runs := 0
	for _, block := range codeBlocks(guide) {
		set := false
		for _, line := range block {
			fields := strings.Fields(line)
			set = set || exported.MatchString(line)
			if len(fields) > 1 && fields[0] == brand.Gateway && (fields[1] == "doctor" || fields[1] == "run") {
				runs++
				if !set {
					t.Errorf("%s runs %q in a code block that does not first export the credential", mcpClientGuide, line)
				}
			}
		}
	}
	return runs
}

// codeBlocks is each fenced code block of text, as its trimmed lines with a
// leading "$ " prompt removed.
func codeBlocks(text string) [][]string {
	var out [][]string
	var cur []string
	fenced := false
	for _, line := range joinedLines(text) {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
			if fenced {
				out = append(out, cur)
				cur = nil
			}
			fenced = !fenced
			continue
		}
		if fenced {
			cur = append(cur, strings.TrimPrefix(trimmed, "$ "))
		}
	}
	return out
}

// TestTheClientsPageListsTheTable: the page has one row for each file setup
// discover looks for, with its client, its id and its path on each system, says
// of the file a plan changes alone that apply writes it, and names what makes a
// plan not applicable: the variable that moves a file and an administrator's
// file on the systems the binaries are built for.
func TestTheClientsPageListsTheTable(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join(repoRoot(t), clientsPage))
	if err != nil {
		t.Fatal(err)
	}
	page := string(raw)
	rows, err := rowsOfFiles(page)
	if err != nil {
		t.Fatalf("%s: %v", clientsPage, err)
	}
	files := clients.Files()
	if len(rows) != len(files) {
		t.Errorf("%s has %d rows of files, and the table %d", clientsPage, len(rows), len(files))
	}
	for _, f := range files {
		cells, listed := rows[string(f.Kind)]
		if !listed {
			t.Errorf("%s has no row for %s", clientsPage, f.Kind)
			continue
		}
		checkRowOfFile(t, f, cells)
		if f.MovedBy != "" && !strings.Contains(page, "`"+f.MovedBy+"`") {
			t.Errorf("%s does not name %s", clientsPage, f.MovedBy)
		}
		for _, path := range slices.Concat(f.ManagedPaths("darwin"), f.ManagedPaths("linux")) {
			if !strings.Contains(page, "`"+path+"`") {
				t.Errorf("%s does not name %s", clientsPage, path)
			}
		}
	}
}

// rowsOfFiles is the cells of each row of the page's table of files, by id. An
// id met twice is refused: one of its rows would be read and the other not.
func rowsOfFiles(page string) (map[string][]string, error) {
	rows := map[string][]string{}
	for _, line := range strings.Split(page, "\n") {
		cells := strings.Split(line, " | ")
		if len(cells) != 5 || !strings.HasPrefix(cells[2], "`") {
			continue
		}
		id := strings.Trim(cells[2], "`")
		if _, met := rows[id]; met {
			return nil, fmt.Errorf("two rows have the id %s", id)
		}
		rows[id] = cells
	}
	return rows, nil
}

// TestTheClientsPageMayNotNameAnIDTwice, whichever of the two rows is the true
// one.
func TestTheClientsPageMayNotNameAnIDTwice(t *testing.T) {
	const (
		row     = "| Cursor | `<project>/.cursor/mcp.json` | `project-dir-mcp-json` | yes | no |\n"
		another = "| Cursor | `~/.cursor/mcp.json` | `home-dir-mcp-json` | yes | no |\n"
		untrue  = "| Zed | `/elsewhere` | `project-dir-mcp-json` | no | yes |\n"
	)
	if rows, err := rowsOfFiles(row + another); err != nil || len(rows) != 2 {
		t.Fatalf("two rows of two ids: %d rows, %v", len(rows), err)
	}
	for name, table := range map[string]string{"another row before": untrue + another + row, "another row after": row + another + untrue, "the same row again": row + row} {
		if rows, err := rowsOfFiles(table); err == nil {
			t.Errorf("%s: read as %d rows, want a refusal", name, len(rows))
		}
	}
}

// checkRowOfFile holds a row to the file it is of.
func checkRowOfFile(t *testing.T, f clients.File, cells []string) {
	t.Helper()
	if cells[0] != "| "+f.Client || cells[3] != "yes" {
		t.Errorf("%s: the row of %s says %q and discover %q", clientsPage, f.Kind, cells[0], cells[3])
	}
	if applies := strings.HasPrefix(cells[4], "yes"); applies != (f.Kind == clients.ProjectMCPJSON) {
		t.Errorf("%s: the row of %s says apply %q", clientsPage, f.Kind, cells[4])
	}
	root := map[clients.Root]string{clients.RootProject: "<project>/", clients.RootHome: "~/"}[f.Root]
	for _, system := range []string{"darwin", "linux"} {
		if path, known := f.Path(system); !known || !strings.Contains(cells[1], "`"+root+path+"`") {
			t.Errorf("%s: the row of %s does not hold its path on %s, %s%s", clientsPage, f.Kind, system, root, path)
		}
	}
}

// TestTheSetupPageStatesTheBounds: each bound on the page is the one the code
// holds. That each is held at its edge is for the packages' own tests.
func TestTheSetupPageStatesTheBounds(t *testing.T) {
	page, err := os.ReadFile(filepath.Join(repoRoot(t), mcpSetupPage))
	if err != nil {
		t.Fatal(err)
	}
	if inventory.MaxBytes != change.MaxBytes || change.MaxBytes != verify.MaxBytes || inventory.MaxFileServers != mcpsetup.MaxServers {
		t.Fatalf("%s gives one bound for what now has several", mcpSetupPage)
	}
	for _, row := range []string{
		fmt.Sprintf("| Inventory, plan, report | %d MiB each |", inventory.MaxBytes>>20),
		fmt.Sprintf("| Backup | %d MiB |", change.MaxBackupBytes>>20),
		fmt.Sprintf("| A project's file; a file in a home directory | %d MiB; %d MiB |", mcpsetup.MaxProjectFileBytes>>20, mcpsetup.MaxHomeFileBytes>>20),
		fmt.Sprintf("| Nesting; servers in a file; a server's name | %d; %d; %d bytes |", mcpsetup.MaxDepth, mcpsetup.MaxServers, mcpsetup.MaxServerNameBytes),
		fmt.Sprintf("| Projects in one `discover` | %d |", inventory.MaxProjects),
		fmt.Sprintf("| Calls a report lists | %d; the rest are counted |", verify.MaxChains),
		fmt.Sprintf("| Leftover files named in a directory | %d; ", inventory.MaxLeftovers),
	} {
		if !strings.Contains(string(page), "\n"+row) {
			t.Errorf("%s has no row %q", mcpSetupPage, row)
		}
	}
}
