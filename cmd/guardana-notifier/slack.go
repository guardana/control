package main

import (
	"context"
	"flag"
	"fmt"

	"github.com/guardana/control/adapters/notifier"
	"github.com/guardana/control/adapters/notifier/slack"
	"github.com/guardana/control/internal/notice"
	"github.com/guardana/control/internal/noticepost"
)

var slackProgram = program{name: "slack", form: "--url-file <file>", declare: declareSlack}

func declareSlack(flags *flag.FlagSet) prepareFunc {
	urlFile := option{name: "url-file", required: true}.add(flags, "read the incoming webhook's URL from this owner-only `file`")
	return func(c common) (sendFunc, error) {
		raw, err := credential(urlFile)
		if err != nil {
			return nil, err
		}
		target, err := slack.ParseTarget(string(raw))
		if err != nil {
			return nil, fmt.Errorf("--%s: %w", urlFile.name, err)
		}
		poster := notifier.NewPoster(target, noticepost.WithRoots(c.roots))
		return func(ctx context.Context, n notice.Notice) (string, error) {
			err := sendSlack(ctx, poster, n)
			switch {
			case err == nil:
				return "accepted by Slack: " + n.NoticeID, nil
			case notifier.ExitStatus(err) == notifier.ExitNothingSent:
				err = fmt.Errorf("%w: %w", errNothingSent, err)
			}
			return "", fmt.Errorf("%s: %w", n.NoticeID, err)
		}, nil
	}
}

func sendSlack(ctx context.Context, poster *notifier.Poster, n notice.Notice) error {
	m, err := notifier.NewMessage(n)
	if err != nil {
		return err
	}
	body, err := slack.Body(m)
	if err != nil {
		return err
	}
	answer, err := poster.Post(ctx, body)
	if err != nil {
		return err
	}
	return slack.Taken(answer)
}
