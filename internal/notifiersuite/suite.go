package notifiersuite

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"

	"github.com/guardana/control/internal/notice"
)

const suiteFormat = "0.1"

// ruleSignature is the rule of a receiver of a signed post. A program sends
// what its service reads, so its cases are counted and never judged.
const ruleSignature = "signature"

var noticeRules = []string{
	"notice-shape", "unknown-kind", "unknown-source", "no-arguments", "held-approval-id",
	"member-value", "notice-id", "delivery-key",
}

// outcome is what a case wants of the program.
type outcome string

const (
	// wantTaken: exit 0 and one message that holds the notice id.
	wantTaken outcome = "taken"
	// wantNotTaken: anything but exit 0, once the service was reached.
	wantNotTaken outcome = "not-taken"
	// wantEnds: it ends by itself, whatever its exit status.
	wantEnds outcome = "ends"
	// wantRefused: it ends by itself, not with 0, and connects to nothing.
	wantRefused outcome = "refused"
)

// planned is one run of the program.
type planned struct {
	rule, name string
	input      []byte
	noticeID   string
	want       outcome
	does       behaviour
	status     int
	// mustEnd fails a program that was killed at the limit where that would
	// otherwise count as "not taken".
	mustEnd bool
}

type noticeFile struct {
	Port   string       `json:"port"`
	Format string       `json:"format"`
	About  string       `json:"about"`
	Cases  []noticeCase `json:"cases"`
}

type noticeCase struct {
	Rule      string          `json:"rule"`
	Case      string          `json:"case"`
	Control   bool            `json:"control"`
	Notice    *string         `json:"notice"`
	Signature json.RawMessage `json:"signature"`
	Want      *struct {
		Refused  string `json:"refused"`
		Key      string `json:"key"`
		NoticeID string `json:"notice_id"`
	} `json:"want"`
}

type programFile struct {
	Port   string        `json:"port"`
	Format string        `json:"format"`
	About  string        `json:"about"`
	Cases  []programCase `json:"cases"`
}

type programCase struct {
	Service Service   `json:"service"`
	Rule    string    `json:"rule"`
	Case    string    `json:"case"`
	Control bool      `json:"control"`
	Does    behaviour `json:"does"`
	Status  int       `json:"status"`
	MustEnd bool      `json:"must_end"`
	Want    outcome   `json:"want"`
}

func badSuite(format string, args ...any) error {
	return fmt.Errorf("%w: %w", ErrSuite, fmt.Errorf(format, args...))
}

// plan is every case of one service: those of cases.json, those built here
// and those of program.json. The count is of the cases of a rule that is not
// a program's.
func plan(dir string, service Service) ([]planned, int, error) {
	cases, notPrograms, err := noticeCases(filepath.Join(dir, "cases.json"))
	if err != nil {
		return nil, 0, err
	}
	built, err := builtCases()
	if err != nil {
		return nil, 0, err
	}
	served, err := programCases(filepath.Join(dir, "program.json"), service)
	if err != nil {
		return nil, 0, err
	}
	cases = slices.Concat(cases, built, served)
	seen := map[string]bool{}
	for _, c := range cases {
		id := c.rule + "/" + c.name
		if seen[id] {
			return nil, 0, badSuite("two cases are named %q", id)
		}
		seen[id] = true
	}
	return cases, notPrograms, nil
}

func readSuite(path string, into any) error {
	raw, err := os.ReadFile(filepath.Clean(path))
	if err != nil {
		return badSuite("%w", err)
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(into); err != nil {
		return badSuite("%s: %w", path, err)
	}
	if _, err := dec.Token(); err != io.EOF {
		return badSuite("%s holds more than one document", path)
	}
	return nil
}

func checkHead(path, port, format string, cases int) error {
	if port != "notifier" || format != suiteFormat || cases == 0 {
		return badSuite("%s: port %q, format %q, %d case(s)", path, port, format, cases)
	}
	return nil
}

func noticeCases(path string) ([]planned, int, error) {
	var file noticeFile
	if err := readSuite(path, &file); err != nil {
		return nil, 0, err
	}
	if err := checkHead(path, file.Port, file.Format, len(file.Cases)); err != nil {
		return nil, 0, err
	}
	var cases []planned
	notPrograms := 0
	for _, c := range file.Cases {
		if c.Rule == ruleSignature && c.Notice == nil && c.Signature != nil {
			notPrograms++
			continue
		}
		p, err := planNotice(c)
		if err != nil {
			return nil, 0, badSuite("%s: %s/%s: %w", path, c.Rule, c.Case, err)
		}
		cases = append(cases, p)
	}
	if len(cases) == 0 {
		return nil, 0, badSuite("%s holds no case a program can be held to", path)
	}
	return cases, notPrograms, nil
}

func planNotice(c noticeCase) (planned, error) {
	switch {
	case !slices.Contains(noticeRules, c.Rule):
		return planned{}, fmt.Errorf("rule %q is not one this runner knows", c.Rule)
	case c.Case == "" || c.Want == nil || c.Notice == nil || c.Signature != nil:
		return planned{}, fmt.Errorf("not one named notice and what is wanted of it")
	case (c.Want.Refused == "") == (c.Want.NoticeID == ""):
		return planned{}, fmt.Errorf("wants neither or both of a refusal and a notice id")
	}
	p := planned{rule: c.Rule, name: c.Case, input: []byte(*c.Notice + "\n"), noticeID: c.Want.NoticeID, want: wantTaken, does: doesTake}
	if c.Want.Refused != "" {
		p.want = wantRefused
	}
	return p, p.agree()
}

// agree holds a case to the port's own reader, so a line built or listed
// wrongly never blames the program.
func (p planned) agree() error {
	n, err := notice.ReadNotice(p.input)
	switch {
	case p.want == wantRefused && err == nil:
		return fmt.Errorf("the notice reader takes a line the case wants refused")
	case p.want != wantRefused && err != nil:
		return fmt.Errorf("the notice reader refuses a line the case wants taken: %w", err)
	case p.want != wantRefused && n.NoticeID != p.noticeID:
		return fmt.Errorf("the notice id is %q, the case wants %q", n.NoticeID, p.noticeID)
	}
	return nil
}

func programCases(path string, service Service) ([]planned, error) {
	var file programFile
	if err := readSuite(path, &file); err != nil {
		return nil, err
	}
	if err := checkHead(path, file.Port, file.Format, len(file.Cases)); err != nil {
		return nil, err
	}
	line, id, err := sampleHeld()
	if err != nil {
		return nil, err
	}
	var cases []planned
	for _, c := range file.Cases {
		if err := c.check(); err != nil {
			return nil, badSuite("%s: %s/%s/%s: %w", path, c.Service, c.Rule, c.Case, err)
		}
		if c.Service != service {
			continue
		}
		cases = append(cases, planned{rule: c.Rule, name: c.Case, input: line, noticeID: id,
			want: c.Want, does: c.Does, status: c.Status, mustEnd: c.MustEnd})
	}
	if len(cases) == 0 {
		return nil, badSuite("%s holds no case of service %q", path, service)
	}
	return cases, nil
}

// check refuses a case this runner would run as something else than it says.
func (c programCase) check() error {
	known, ok := behaviours[c.Service]
	if !ok {
		return fmt.Errorf("service %q is not one this runner knows", c.Service)
	}
	takesStatus, ok := known[c.Does]
	switch {
	case !ok:
		return fmt.Errorf("a service that does %q is not one this runner knows", c.Does)
	case c.Rule == "" || c.Case == "" || c.Rule == ruleBuilt || slices.Contains(noticeRules, c.Rule):
		return fmt.Errorf("no name of its own")
	}
	return c.checkOutcome(takesStatus)
}

func (c programCase) checkOutcome(takesStatus bool) error {
	switch {
	case takesStatus != (c.Status != 0) || takesStatus && (c.Status < 300 || c.Status > 599):
		return fmt.Errorf("status %d for a service that does %q", c.Status, c.Does)
	case !slices.Contains([]outcome{wantTaken, wantNotTaken, wantEnds}, c.Want):
		return fmt.Errorf("wants %q, which this runner does not know", c.Want)
	case (c.Want == wantTaken) != (c.Does == doesTake):
		return fmt.Errorf("wants %q of a service that does %q", c.Want, c.Does)
	}
	return nil
}
