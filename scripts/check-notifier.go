//go:build ignore

// Command check-notifier holds a notifier program to the notifier/v1alpha1
// suite against a stand-in for its service on this machine:
//
//	go run scripts/check-notifier.go --service http --answer 200:ok -- \
//	    ./my-notifier --url-file {url_file} --ca-file {ca_file}
//	go run scripts/check-notifier.go --service smtp -- \
//	    ./my-notifier --server {server} --password-file {password_file} --ca-file {ca_file}
//
// Each placeholder becomes one thing the case decides: a file holding the
// https address to post to, the mail server as address:port (STARTTLS, then
// AUTH PLAIN with any user name), a file holding its password, and the PEM
// certificate to trust in place of the system's roots. The program's output
// is searched for the address and the password as they are spelled, in any
// case, and not for an encoded form.
//
// Run it from the root module's directory. It exits 0 when every case was
// run and passed, 1 when the program failed one, and 2 when the run could
// not be made, which says nothing of the program; "go run" prints that
// status and exits 1 for both. Everything it decides lives in
// internal/notifiersuite, which the gate compiles, vets, lints and tests.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"

	"github.com/guardana/control/internal/notifiersuite"
)

const suite = "testdata/ports/notifier"

func main() {
	flags := flag.NewFlagSet("check-notifier", flag.ExitOnError)
	service := flags.String("service", "", "the kind of `server` the program sends to: http or smtp")
	answer := flags.String("answer", "", "http only: the `status:body` that says the service took a message, such as 200:ok")
	limit := flags.Duration("limit", notifiersuite.DefaultLimit, "how long one case may take, which is what notify calls its timeout")
	mustEnd := flags.Bool("must-end", false, "fail a program killed at the limit in every case, also where notify would count its notice as not taken")
	mustSendOnce := flags.Bool("must-send-once", false, "fail a program that sent more than one message in a case")
	// ExitOnError: Parse returns no error.
	_ = flags.Parse(os.Args[1:])
	if flags.NArg() == 0 {
		fail(errors.New("no program: name it and its arguments after --"))
	}
	if *limit <= 0 {
		fail(fmt.Errorf("--limit %s is not above 0", *limit))
	}
	o := notifiersuite.Options{Dir: suite, Service: notifiersuite.Service(*service), Program: flags.Arg(0), Args: flags.Args()[1:],
		Limit: *limit, MustEnd: *mustEnd, MustSendOnce: *mustSendOnce}
	if *answer != "" {
		var err error
		if o.Answer, err = notifiersuite.ParseAnswer(*answer); err != nil {
			fail(err)
		}
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	report, err := notifiersuite.Run(ctx, o)
	if err != nil {
		fail(err)
	}
	if err := report.Write(os.Stdout); err != nil {
		fail(err)
	}
	if !report.Passed() {
		os.Exit(1)
	}
}

func fail(err error) {
	fmt.Fprintf(os.Stderr, "check-notifier: %v\n", err)
	os.Exit(2)
}
