package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"slices"

	"github.com/guardana/control/adapters/notifier"
	"github.com/guardana/control/adapters/notifier/mail"
	"github.com/guardana/control/internal/notice"
)

const mailForm = "--server <host:port> --from <address> --to <address>...\n" +
	"      --tls starttls|implicit|none [--username <name> --password-file <file>]"

var mailProgram = program{name: "mail", form: mailForm, declare: declareMail}

// mailFlags are the flags of mail alone.
type mailFlags struct{ server, from, to, mode, username, passwordFile *option }

func declareMail(flags *flag.FlagSet) prepareFunc {
	f := mailFlags{
		server: option{name: "server", required: true}.add(flags, "the mail server, as `host:port`"),
		from:   option{name: "from", required: true}.add(flags, "the sender's bare `address`"),
		to: option{name: "to", required: true, most: mail.MaxRecipients}.add(flags,
			fmt.Sprintf("a recipient's bare `address`; given 1 to %d times", mail.MaxRecipients)),
		mode: option{name: "tls", required: true, check: checkTLSMode}.add(flags,
			"the `mode`: starttls, implicit, or none, which sends in clear and takes no --username"),
		username:     option{name: "username"}.add(flags, "log in as this `name`; goes with --password-file"),
		passwordFile: option{name: "password-file"}.add(flags, "read the password from this owner-only `file`; goes with --username"),
	}
	return f.prepare
}

func (f mailFlags) prepare(c common) (sendFunc, error) {
	if err := checkLogin(f.mode, f.username, f.passwordFile); err != nil {
		return nil, err
	}
	settings := mail.Settings{Mode: mail.Mode(f.mode.String()), Roots: c.roots, Username: f.username.String()}
	var err error
	if settings.Server, err = mail.ParseServer(f.server.String()); err != nil {
		return nil, fmt.Errorf("--%s: %w", f.server.name, err)
	}
	if settings.From, err = mail.ParseAddress(f.from.String()); err != nil {
		return nil, fmt.Errorf("--%s: %w", f.from.name, err)
	}
	for _, value := range f.to.values {
		to, err := mail.ParseAddress(value)
		if err != nil {
			return nil, fmt.Errorf("--%s: %w", f.to.name, err)
		}
		settings.To = append(settings.To, to)
	}
	if f.passwordFile.given() {
		if settings.Password, err = credential(f.passwordFile); err != nil {
			return nil, err
		}
	}
	sender, err := mail.NewSender(settings)
	if err != nil {
		return nil, err
	}
	return func(ctx context.Context, n notice.Notice) (string, error) {
		m, err := notifier.NewMessage(n)
		if err == nil {
			err = sender.Send(ctx, m)
		}
		switch notifier.ExitStatus(err) {
		case notifier.ExitTaken:
			return "accepted by the mail server: " + n.NoticeID + "; delivery to a mailbox is not known here", nil
		case notifier.ExitNothingSent:
			return "", fmt.Errorf("%s: %w: %w", n.NoticeID, errNothingSent, err)
		}
		return "", fmt.Errorf("%s: %w", n.NoticeID, err)
	}, nil
}

func checkTLSMode(value string) error {
	if !slices.Contains([]mail.Mode{mail.StartTLS, mail.Implicit, mail.None}, mail.Mode(value)) {
		return errors.New("is starttls, implicit or none")
	}
	return nil
}

// checkLogin refuses half a login, and one that would cross the network in
// clear.
func checkLogin(mode, username, passwordFile *option) error {
	switch {
	case username.given() != passwordFile.given():
		return errors.New("--username and --password-file go together")
	case username.given() && mode.String() == string(mail.None):
		return errors.New("--tls none sends in clear, so it takes no --username, to a loopback address too")
	}
	return nil
}
