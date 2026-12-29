package main

import (
	"bytes"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"flag"
	"fmt"
	"io"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/guardana/control/internal/files"
	"github.com/guardana/control/internal/noticepost"
)

// maxCABytes bounds a --ca-file; a system's whole bundle is a quarter of it.
const maxCABytes = 1 << 20

// defaultTimeout is below notify's own 30 seconds, so that the program can
// still say why it stopped.
const (
	defaultTimeout = 20 * time.Second
	maxTimeout     = 5 * time.Minute
)

// option is one flag of a program. Its refusal says what the flag wants and
// never what it was given, which may be a credential in the wrong place.
type option struct {
	name     string
	required bool
	// most is how often the flag may be given; zero is once.
	most int
	// def is the value when the flag is not given.
	def   string
	check func(value string) error

	values []string
}

// add declares o on flags and returns it.
func (o option) add(flags *flag.FlagSet, usage string) *option {
	o.most = max(o.most, 1)
	flags.Var(&o, o.name, usage)
	return &o
}

// String is the value, or the values with a comma between them.
func (o *option) String() string {
	if len(o.values) == 0 {
		return o.def
	}
	return strings.Join(o.values, ",")
}

// Set takes one value or returns why it is refused.
func (o *option) Set(value string) error {
	switch {
	case value == "":
		return errors.New("is empty")
	case len(o.values) == o.most && o.most == 1:
		return errors.New("is given once")
	case len(o.values) == o.most:
		return errors.New("is given at most " + strconv.Itoa(o.most) + " times")
	}
	if o.check != nil {
		if err := o.check(value); err != nil {
			return err
		}
	}
	o.values = append(o.values, value)
	return nil
}

func (o *option) given() bool { return len(o.values) > 0 }

// parse reads args into flags. The flag package's own parser would print what
// it refuses, so this one refuses by the flag's name or the argument's place.
// It returns flag.ErrHelp when help was asked for.
func parse(name string, flags *flag.FlagSet, args []string) error {
	for i := 0; i < len(args); i++ {
		word, value, joined := strings.Cut(args[i], "=")
		word, dashed := strings.CutPrefix(word, "-")
		word = strings.TrimPrefix(word, "-")
		switch {
		case !dashed:
			return fmt.Errorf("argument %d is not a flag, and %s takes flags alone", i+1, name)
		case flags.Lookup(word) != nil:
		case word == "h" || word == "help":
			return flag.ErrHelp
		default:
			return unknownFlag(name, word, i+1)
		}
		if !joined {
			i++
			if i == len(args) {
				return errors.New("--" + word + " takes a value")
			}
			value = args[i]
		}
		if err := flags.Set(word, value); err != nil {
			return fmt.Errorf("--%s %w", word, err)
		}
	}
	return missing(flags)
}

// unknownFlag names word only when it is a flag of another program.
func unknownFlag(name, word string, place int) error {
	for _, p := range programs {
		other := p.flagSet(io.Discard)
		p.declare(other)
		if other.Lookup(word) != nil {
			return fmt.Errorf("--%s is a flag of %s, not of %s", word, p.name, name)
		}
	}
	return fmt.Errorf("argument %d is no flag %s takes; -h lists them", place, name)
}

// missing refuses the first required flag, by name, that was not given.
func missing(flags *flag.FlagSet) error {
	var refused error
	flags.VisitAll(func(f *flag.Flag) {
		if o, ok := f.Value.(*option); ok && o.required && !o.given() && refused == nil {
			refused = errors.New("--" + o.name + " is required")
		}
	})
	return refused
}

const commonForm = "[--ca-file <pem>] [--timeout <duration>]"

// commonFlags are the flags every program takes.
type commonFlags struct{ caFile, limit *option }

// common is what the flags every program takes say.
type common struct {
	// roots replaces the system's roots; nil keeps them.
	roots *x509.CertPool
}

func declareCommon(flags *flag.FlagSet) commonFlags {
	return commonFlags{
		caFile: option{name: "ca-file"}.add(flags, "trust the certificates in this `pem` file in place of the system's roots"),
		limit: option{name: "timeout", def: defaultTimeout.String(), check: checkTimeout}.add(flags,
			"the `duration` the whole program may take, above 0 and at most "+maxTimeout.String()+"; keep it below notify's own"),
	}
}

func checkTimeout(value string) error {
	if d, err := time.ParseDuration(value); err != nil || d <= 0 || d > maxTimeout {
		return errors.New("is a duration above 0 and at most " + maxTimeout.String() + ", such as " + defaultTimeout.String())
	}
	return nil
}

// timeout is the duration checkTimeout took, or the default. A value it
// refuses gives a program no time at all.
func (c commonFlags) timeout() time.Duration {
	d, err := time.ParseDuration(c.limit.String())
	if err != nil {
		return 0
	}
	return d
}

func (c commonFlags) read() (common, error) {
	if !c.caFile.given() {
		return common{}, nil
	}
	// Whoever may write this file says which servers are trusted.
	raw, err := files.ReadRegular(c.caFile.String(), maxCABytes, 0o022)
	if err != nil {
		return common{}, fileRefusal(c.caFile,
			"a regular file that the group and others cannot write, of at most "+strconv.Itoa(maxCABytes)+" bytes", err)
	}
	roots, err := certificates(raw)
	if err != nil {
		return common{}, fmt.Errorf("--%s %w", c.caFile.name, err)
	}
	return common{roots: roots}, nil
}

// certificates is a pool of every certificate in raw. A block that is not one
// is refused: a root that was skipped would show only as a failed handshake.
func certificates(raw []byte) (*x509.CertPool, error) {
	roots, n := x509.NewCertPool(), 0
	for block, rest := pem.Decode(raw); block != nil; block, rest = pem.Decode(rest) {
		cert, err := x509.ParseCertificate(block.Bytes)
		if err != nil || block.Type != "CERTIFICATE" {
			return nil, fmt.Errorf("holds a PEM block, number %d, that is not a certificate", n+1)
		}
		roots.AddCert(cert)
		n++
	}
	if n == 0 || n != bytes.Count(raw, []byte("-----BEGIN ")) {
		return nil, errors.New("holds no certificate in PEM, or one that does not decode")
	}
	return roots, nil
}

// credential reads the owner-only file o names. A refusal names the flag and
// neither the path, which may be the credential itself, nor the content.
func credential(o *option) ([]byte, error) {
	raw, err := noticepost.ReadCredential(o.String())
	if err != nil {
		return nil, fileRefusal(o, fmt.Sprintf(
			"a regular file of this account, not a link, that the group and others cannot reach, not empty and at most %d bytes",
			noticepost.MaxCredentialBytes), err)
	}
	return raw, nil
}

// fileRefusal says what o's file has to be, and why it was refused when a
// constant text or the system's own error says so without a path.
func fileRefusal(o *option, wants string, err error) error {
	why := ""
	var refusal files.Error
	var errno syscall.Errno
	switch {
	case errors.As(err, &refusal):
		why = " (" + strings.TrimPrefix(refusal.Error(), "files: ") + ")"
	case errors.As(err, &errno):
		why = " (" + errno.Error() + ")"
	}
	return errors.New("--" + o.name + " has to name " + wants + why)
}
