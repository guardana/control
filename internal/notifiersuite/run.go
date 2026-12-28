package notifiersuite

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	// DefaultLimit is how long notify itself lets a program run.
	DefaultLimit = 30 * time.Second
	// maxOutput bounds what is kept of a program's output in one case.
	maxOutput = 1 << 20
	// waitDelay is notify's: how long a program's output is waited for once
	// it exited or was killed.
	waitDelay = 2 * time.Second
	// workers is how many cases run at once.
	workers = 8
)

// baseEnv is all of this process's environment notify hands a program.
var baseEnv = []string{"PATH", "HOME", "LANG", "LC_ALL", "TMPDIR", "USER"}

// Options say what program is held to the suite, and how.
type Options struct {
	// Dir holds cases.json and program.json, the port's case files.
	Dir     string
	Service Service
	// Answer is how an HTTP service says that it took a message.
	Answer Answer
	// Program and Args are the command, run with no shell. The arguments
	// hold a placeholder for each thing a case decides: {url_file} and
	// {ca_file} for HTTP; {server}, {password_file} and {ca_file} for SMTP.
	Program string
	Args    []string
	// Limit is how long one case may take; 0 is DefaultLimit.
	Limit time.Duration
	// MustEnd fails a program killed at the limit in every case, also where
	// notify would only count its notice as not taken.
	MustEnd bool
	// MustSendOnce fails a program that sent more than one message in a case.
	// Without it, only a repeat of a notice the service took fails.
	// Every HTTP request that came whole counts, on whatever connection and
	// whatever its method and address. One cut short does not, nor does a
	// mail sent behind one that is never answered.
	MustSendOnce bool

	// stall, when set, kills a program that need not end this long after its
	// service began to keep it waiting, instead of at the limit.
	stall time.Duration
}

var placeholders = map[Service][]string{
	HTTP: {"{url_file}", "{ca_file}"},
	SMTP: {"{server}", "{password_file}", "{ca_file}"},
}

var placeholder = regexp.MustCompile(`\{[A-Za-z0-9_-]+\}`)

func (o Options) check() error {
	needed, ok := placeholders[o.Service]
	switch {
	case !ok:
		return fmt.Errorf("%w: service %q is neither %q nor %q", ErrOptions, o.Service, HTTP, SMTP)
	case o.Program == "":
		return fmt.Errorf("%w: no program", ErrOptions)
	case o.Limit < 0:
		return fmt.Errorf("%w: a limit of %s", ErrOptions, o.Limit)
	case o.Service == HTTP && !o.Answer.valid():
		return fmt.Errorf("%w: an HTTP service needs the answer it takes a message with", ErrOptions)
	case o.Service != HTTP && o.Answer != Answer{}:
		return fmt.Errorf("%w: only an HTTP service has an answer", ErrOptions)
	}
	return o.checkPlaceholders(needed)
}

func (o Options) checkPlaceholders(needed []string) error {
	if placeholder.MatchString(o.Program) {
		return fmt.Errorf("%w: the program's name holds one", ErrPlaceholder)
	}
	found := map[string]bool{}
	for _, arg := range o.Args {
		for _, p := range placeholder.FindAllString(arg, -1) {
			if !slices.Contains(needed, p) {
				return fmt.Errorf("%w: %s is not one of %s", ErrPlaceholder, p, strings.Join(needed, " "))
			}
			found[p] = true
		}
	}
	for _, p := range needed {
		if !found[p] {
			return fmt.Errorf("%w: no %s, so the program cannot be told what the case decides", ErrPlaceholder, p)
		}
	}
	return nil
}

// Run holds the program to every case of its service. The error is of a run
// that could not be made or finished, and then nothing is known of the
// program; what the program did wrong is in the report.
func Run(ctx context.Context, o Options) (Report, error) {
	if err := o.check(); err != nil {
		return Report{}, err
	}
	cases, notPrograms, err := plan(o.Dir, o.Service)
	if err != nil {
		return Report{}, err
	}
	report, err := run(ctx, o, cases)
	report.NotPrograms = notPrograms
	return report, err
}

type runner struct {
	Options
	certs certificates
	dir   string
}

func run(ctx context.Context, o Options, cases []planned) (report Report, err error) {
	if o.Limit == 0 {
		o.Limit = DefaultLimit
	}
	certs, err := newCertificates(time.Now())
	if err != nil {
		return Report{}, err
	}
	dir, err := os.MkdirTemp("", "notifier-suite-")
	if err != nil {
		return Report{}, fmt.Errorf("making the run's directory: %w", err)
	}
	defer func() { err = errors.Join(err, os.RemoveAll(dir)) }()
	r := &runner{Options: o, certs: certs, dir: dir}

	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	results := make([]*Result, len(cases))
	next := make(chan int)
	var working sync.WaitGroup
	for range workers {
		working.Go(func() {
			for i := range next {
				failures, err := r.one(ctx, i, cases[i])
				if err != nil {
					cancel(fmt.Errorf("%s/%s: %w", cases[i].rule, cases[i].name, err))
					continue
				}
				results[i] = &Result{Rule: cases[i].rule, Case: cases[i].name, Failures: failures}
			}
		})
	}
	for i := range cases {
		select {
		case next <- i:
		case <-ctx.Done():
		}
	}
	close(next)
	working.Wait()
	report = Report{Service: o.Service, Planned: len(cases)}
	for _, result := range results {
		if result != nil {
			report.Results = append(report.Results, *result)
		}
	}
	return report, context.Cause(ctx)
}

// stage is the stand-in of one case and what the program is told of it.
type stage struct {
	service, elsewhere *standIn
	secrets            []string
	replace            *strings.Replacer
}

func (r *runner) one(ctx context.Context, i int, c planned) ([]Failure, error) {
	runCtx, kill := context.WithCancel(ctx)
	defer kill()
	stalled := func() {
		if r.stall > 0 && !c.mustEnd && !r.MustEnd {
			time.AfterFunc(r.stall, kill)
		}
	}
	s, err := r.set(ctx, i, c, stalled)
	if err != nil {
		return nil, err
	}
	limit := time.AfterFunc(r.Limit, kill)
	end, launchErr := r.launch(runCtx, kill, s.replace, c.input)
	limit.Stop()
	o := observed{ended: end, secrets: s.secrets}
	o.service, err = s.service.stop(ctx)
	if s.elsewhere != nil {
		var elsewhereErr error
		o.elsewhere, elsewhereErr = s.elsewhere.stop(ctx)
		err = errors.Join(err, elsewhereErr)
	}
	if err := errors.Join(ctx.Err(), launchErr, err); err != nil {
		return nil, err
	}
	return judge(c, o, r.Options), nil
}

// set starts the case's stand-ins and writes its files.
func (r *runner) set(ctx context.Context, i int, c planned, stalled func()) (stage, error) {
	secrets := []string{marker(), marker()}
	dir := filepath.Join(r.dir, strconv.Itoa(i))
	if err := os.Mkdir(dir, 0o700); err != nil {
		return stage{}, fmt.Errorf("making the case's directory: %w", err)
	}
	place := func(name string, content []byte) (string, error) {
		path := filepath.Join(dir, name)
		return path, os.WriteFile(path, content, 0o600)
	}
	caFile, err := place("ca.pem", r.certs.trusted)
	if err != nil {
		return stage{}, err
	}
	s := stage{secrets: secrets}
	config := r.certs.config(c.does)
	if r.Service == SMTP {
		passwordFile, err := place("password", []byte(secrets[0]+"\n"))
		if err != nil {
			return stage{}, err
		}
		server, err := newSMTPStandIn(ctx, secrets[0], config, c.does, stalled)
		if err != nil {
			return stage{}, err
		}
		server.start(server.take)
		s.service = server.standIn
		s.replace = strings.NewReplacer("{server}", server.address(), "{password_file}", passwordFile, "{ca_file}", caFile)
		return s, nil
	}
	server, err := newHTTPStandIn(ctx, "/notify/"+secrets[0]+"?sig="+secrets[1], config, c, r.Answer, stalled)
	if err != nil {
		return stage{}, err
	}
	urlFile, err := place("url", []byte(server.url()+"\n"))
	if err == nil && c.does == doesRedirect {
		var second *httpStandIn
		second, err = newHTTPStandIn(ctx, "/elsewhere", config, planned{does: doesTake}, r.Answer, func() {})
		if err == nil {
			second.start(second.take)
			s.elsewhere, server.elsewhere = second.standIn, second.url()
		}
	}
	if err != nil {
		return stage{}, errors.Join(err, server.listener.Close())
	}
	server.start(server.take)
	s.service = server.standIn
	s.replace = strings.NewReplacer("{url_file}", urlFile, "{ca_file}", caFile)
	return s, nil
}

// marker is a secret no output holds by chance.
func marker() string {
	var b [16]byte
	// Read never fails: it ends the process instead.
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// launch runs the program once as notify does: the line on its standard
// input, notify's environment, no shell, a process group of its own.
func (r *runner) launch(ctx context.Context, kill func(), replace *strings.Replacer, line []byte) (ended, error) {
	args := make([]string, len(r.Args))
	for i, arg := range r.Args {
		args[i] = replace.Replace(arg)
	}
	defer kill()
	//nolint:gosec // G204: running the program its caller names is what this package is for, and no shell runs it
	cmd := exec.CommandContext(ctx, r.Program, args...)
	out := &output{}
	cmd.Stdin, cmd.Env, cmd.WaitDelay = bytes.NewReader(line), programEnv(), waitDelay
	cmd.Stdout, cmd.Stderr = out, out
	ownGroup(cmd)
	if err := cmd.Start(); err != nil {
		return ended{}, fmt.Errorf("starting the program: %w", err)
	}
	err := cmd.Wait()
	killed := err != nil && ctx.Err() != nil
	if err := endGroup(cmd); err != nil {
		return ended{}, err
	}
	return ended{killed: killed, err: err, output: out.kept.Bytes(), flooded: out.over}, nil
}

func programEnv() []string {
	env := []string{}
	for _, name := range baseEnv {
		if value, ok := os.LookupEnv(name); ok {
			env = append(env, name+"="+value)
		}
	}
	return env
}

// output keeps the first maxOutput bytes a program writes and reads the
// rest, so a program that writes more is not held up by it.
type output struct {
	kept bytes.Buffer
	over bool
}

func (o *output) Write(p []byte) (int, error) {
	if room := maxOutput - o.kept.Len(); len(p) > room {
		o.over = true
		o.kept.Write(p[:room])
		return len(p), nil
	}
	return o.kept.Write(p)
}
