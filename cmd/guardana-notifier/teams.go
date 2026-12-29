package main

import (
	"context"
	"flag"
	"fmt"

	"github.com/guardana/control/adapters/notifier"
	"github.com/guardana/control/adapters/notifier/teams"
	"github.com/guardana/control/internal/notice"
	"github.com/guardana/control/internal/noticepost"
)

var teamsProgram = program{name: "teams", form: "--url-file <file>", declare: declareTeams}

func declareTeams(flags *flag.FlagSet) prepareFunc {
	urlFile := option{name: "url-file", required: true}.add(flags, "read the workflow's URL from this owner-only `file`")
	return func(c common) (sendFunc, error) {
		raw, err := credential(urlFile)
		if err != nil {
			return nil, err
		}
		// The service names no host its workflows stay on, so any is taken.
		target, err := notifier.ParseTarget(string(raw))
		if err != nil {
			return nil, fmt.Errorf("--%s: %w", urlFile.name, err)
		}
		return sendTeams(notifier.NewPoster(target, noticepost.WithRoots(c.roots))), nil
	}
}

// sendTeams posts a notice with poster and words how that ended.
func sendTeams(poster *notifier.Poster) sendFunc {
	return func(ctx context.Context, n notice.Notice) (string, error) {
		status, err := postTeams(ctx, poster, n)
		switch {
		case err == nil:
			return fmt.Sprintf("accepted by the Teams workflow (HTTP %d): %s; whether it was posted is not known here", status, n.NoticeID), nil
		case notifier.ExitStatus(err) == notifier.ExitNothingSent:
			return "", fmt.Errorf("%s: %w: %w", n.NoticeID, errNothingSent, err)
		}
		return "", fmt.Errorf("%s: %w", n.NoticeID, err)
	}
}

// postTeams is the status the workflow accepted n with.
func postTeams(ctx context.Context, poster *notifier.Poster, n notice.Notice) (int, error) {
	m, err := notifier.NewMessage(n)
	if err != nil {
		return 0, err
	}
	body, err := teams.Body(m)
	if err != nil {
		return 0, err
	}
	answer, err := poster.Post(ctx, body)
	if err != nil {
		return 0, err
	}
	return answer.Status, teams.Taken(answer)
}
