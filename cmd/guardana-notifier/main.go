// Command line entry point for the notifier. `slack`, `teams` and `mail` each
// read one notifier/v1alpha1 notice on standard input and send it once to
// their service, as the program `notify --format notice` starts for each
// notice. The binary links no code that files or answers an approval.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"slices"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/guardana/control/internal/brand"
	"github.com/guardana/control/internal/keytext"
	"github.com/guardana/control/internal/notice"
)

// Written by the linker (-ldflags "-X main.version=..."), never by this
// program. An unstamped build reports "dev" rather than a release number it
// cannot back up.
var version = "dev"

const statusLine = "docs/status.md says what this build does and what it does not"

// Exit statuses. notify reads 0 as a delivery and never hands that notice
// over again, so nothing but a message the service took may end in it.
const (
	exitTaken   = 0
	exitTried   = 1
	exitNothing = 2
)

const (
	// maxInputBytes bounds standard input; the longest notice is under 17 KiB.
	maxInputBytes = 32 << 10
	// maxLineBytes bounds each line this program prints of its own.
	maxLineBytes = 1 << 10
	// lineWait is how long the line of a taken message is waited for at most.
	// notify may stop this program long before the program's own limit, and
	// would then send the message again.
	lineWait = time.Second
	// lastWord is how long the same line is waited for once that or the
	// program's time is up, so one taken at the very limit is still said.
	lastWord = 100 * time.Millisecond
)

// Error is a refusal by this program, matched with errors.Is.
type Error string

// Error returns the refusal's text.
func (e Error) Error() string { return string(e) }

// errNothingSent marks an error of a sendFunc that ended before anything
// could reach the service. Any other error leaves that open.
const errNothingSent Error = "nothing was sent"

// program is one service this binary sends to: the word that names it, the
// form of its flags as the help spells them, and what declares them.
type program struct {
	name, form string
	declare    func(flags *flag.FlagSet) prepareFunc
}

// prepareFunc judges the parsed flags, reads the credential and returns what
// sends with them. Its error is printed, so it holds no value it was given.
type prepareFunc func(c common) (sendFunc, error)

// sendFunc sends one notice, once, and returns by itself once ctx ends. With
// a nil error the service took the message and accepted says so. Both texts
// are printed: neither holds a credential, the service's text or a value of
// the notice other than its notice_id.
type sendFunc func(ctx context.Context, n notice.Notice) (accepted string, err error)

// programs is the one listing: the help and the dispatch are rendered from
// it, in this order.
var programs = []program{slackProgram, teamsProgram, mailProgram}

func main() {
	// A closed standard output or error is then a write that fails. The signal
	// would end the program with a status notify takes for no delivery, and
	// the message would be sent again.
	signal.Ignore(syscall.SIGPIPE)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	os.Exit(run(ctx, os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

// run dispatches args and returns the exit status.
func run(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		if fed(stdin) {
			return refuse(stderr, "", errors.New("something is on standard input and no program is named: slack, teams or mail"))
		}
		return printVersion(stdout, stderr)
	}
	if slices.Contains([]string{"--help", "-help", "-h", "--version", "-version"}, args[0]) {
		_, _ = io.WriteString(stderr, helpText())
		return exitNothing
	}
	i := slices.IndexFunc(programs, func(p program) bool { return p.name == args[0] })
	if i < 0 {
		return refuse(stderr, "", errors.New("the first argument is not slack, teams or mail; --help lists what each takes"))
	}
	return programs[i].run(ctx, args[1:], stdin, stdout, stderr)
}

// fed reports whether standard input is anything but a terminal or the null
// device. Printing the version ends in 0, which notify would take for a
// delivery of the notice it wrote here.
func fed(stdin io.Reader) bool {
	f, ok := stdin.(*os.File)
	if !ok {
		return true
	}
	info, err := f.Stat()
	return err != nil || info.Mode()&os.ModeCharDevice == 0
}

func printVersion(stdout, stderr io.Writer) int {
	if _, err := fmt.Fprintf(stdout, "%s %s (%s)\n%s\n", brand.Notifier, version, brand.Name, statusLine); err != nil {
		return refuse(stderr, "version", errors.New("standard output could not be written"))
	}
	return exitTaken
}

// run is one program from its flags to its exit status. The time it may take
// begins before the credential is read and covers the wait for the notice.
func (p program) run(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	flags := p.flagSet(io.Discard)
	c := declareCommon(flags)
	prepare := p.declare(flags)
	if err := parse(p.name, flags, args); errors.Is(err, flag.ErrHelp) {
		flags.SetOutput(keytext.Writer(stderr))
		flags.Usage()
		return exitNothing
	} else if err != nil {
		return refuse(stderr, p.name, err)
	}
	ctx, cancel := context.WithTimeout(ctx, c.timeout())
	defer cancel()
	settings, err := c.read()
	if err != nil {
		return refuse(stderr, p.name, err)
	}
	send, err := prepare(settings)
	if err != nil {
		return refuse(stderr, p.name, err)
	}
	n, err := readNotice(ctx, stdin)
	if err != nil {
		return refuse(stderr, p.name, err)
	}
	accepted, err := send(ctx, n)
	switch {
	case errors.Is(err, errNothingSent):
		return refuse(stderr, p.name, err)
	case err != nil:
		writeLine(stderr, prefix(p.name)+err.Error())
		return exitTried
	}
	// The service took the message, so a standard output nobody reads must
	// not make notify send it again.
	writeLineWithin(ctx, stdout, accepted)
	return exitTaken
}

// flagSet is the program's empty flag set, writing to out.
func (p program) flagSet(out io.Writer) *flag.FlagSet {
	flags := flag.NewFlagSet(brand.Notifier+" "+p.name, flag.ContinueOnError)
	flags.SetOutput(out)
	return flags
}

// readNotice reads one notice line. More than maxInputBytes is refused
// without being parsed, and an input still open when ctx ends is left unread.
func readNotice(ctx context.Context, stdin io.Reader) (notice.Notice, error) {
	type input struct {
		raw []byte
		err error
	}
	read := make(chan input, 1)
	go func() {
		raw, err := io.ReadAll(io.LimitReader(stdin, maxInputBytes+1))
		read <- input{raw, err}
	}()
	var in input
	select {
	case in = <-read:
	case <-ctx.Done():
		return notice.Notice{}, errors.New("standard input did not end before the program had to stop")
	}
	switch {
	case in.err != nil:
		return notice.Notice{}, errors.New("standard input could not be read")
	case len(in.raw) > maxInputBytes:
		return notice.Notice{}, fmt.Errorf("standard input holds more than %d bytes, and one notice is shorter", maxInputBytes)
	}
	n, err := notice.ReadNotice(in.raw)
	if err != nil {
		return notice.Notice{}, noticeRefusal(err)
	}
	return n, nil
}

// noticeMembers are the member names a refusal may print. Any other name is
// text of the refused input.
var noticeMembers = []string{
	"kind", "notice_id", "source", "tenant_id", "project_id",
	"finding_id", "verdict", "rule_id", "rule_version", "run_id", "procedure_id", "procedure_version",
	"approval_id", "action_digest", "tool_name", "principal", "expires_at",
}

// noticeRefusal words a refusal of the notice reader without its text, which
// may repeat the input.
func noticeRefusal(err error) error {
	why := "not one canonical line"
	var r *notice.Refusal
	if errors.As(err, &r) && r.Member != "line" {
		why = "it holds a member no notice has"
		if slices.Contains(noticeMembers, r.Member) {
			why = "refused over " + r.Member
		}
	}
	return errors.New("standard input is not a " + notice.NoticeKind + " notice: " + why)
}

// helpText is what --help prints: a line for each program, what they share,
// then each one's flags as the flag package spells them.
func helpText() string {
	var b strings.Builder
	b.WriteString("usage:\n")
	for _, p := range programs {
		b.WriteString("  " + brand.Notifier + " " + p.name + " " + p.form + " " + commonForm + "\n")
	}
	fmt.Fprintf(&b, "\nEach reads one %s notice, at most %d bytes, on standard input and sends it once.\n"+
		"Exit status: 0 the service took the message; 1 it was tried and is not known to be taken; 2 nothing was sent.\n",
		notice.NoticeKind, maxInputBytes)
	for _, p := range programs {
		b.WriteString("\n" + p.name + "\n")
		flags := p.flagSet(&b)
		declareCommon(flags)
		p.declare(flags)
		flags.PrintDefaults()
	}
	return b.String()
}

// refuse prints why nothing was sent and returns the status that says so.
func refuse(stderr io.Writer, program string, err error) int {
	writeLine(stderr, prefix(program)+err.Error())
	return exitNothing
}

func prefix(program string) string {
	if program == "" {
		return brand.Notifier + ": "
	}
	return brand.Notifier + ": " + program + ": "
}

// writeLineWithin is writeLine, left unfinished lastWord after ctx ends or
// lineWait passed: a full pipe nobody drains blocks a write for ever.
func writeLineWithin(ctx context.Context, w io.Writer, line string) {
	ctx, cancel := context.WithTimeout(ctx, lineWait)
	defer cancel()
	written := make(chan struct{})
	go func() {
		defer close(written)
		writeLine(w, line)
	}()
	select {
	case <-written:
		return
	case <-ctx.Done():
	}
	select {
	case <-written:
	case <-time.After(lastWord):
	}
}

// writeLine is a best-effort write of one line of at most maxLineBytes and
// its newline, with no key text and nothing a terminal obeys. The exit status
// says what happened whether or not the line arrives.
func writeLine(w io.Writer, line string) {
	const cut = "..."
	line = keytext.Printable(line)
	if len(line) > maxLineBytes {
		end := maxLineBytes - len(cut)
		for end > 0 && !utf8.RuneStart(line[end]) {
			end--
		}
		line = line[:end] + cut
	}
	_, _ = io.WriteString(w, line+"\n")
}
