package main

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"google.golang.org/protobuf/proto"

	controlv1 "github.com/guardana/control/api/gen/go/guardana/control/v1"
	"github.com/guardana/control/internal/policy/bundle"
	"github.com/guardana/control/internal/policy/rules"
	"github.com/guardana/control/internal/policywatch"
)

// doctorPrincipal is the key doctor reports what stands in for an enforcement
// API caller under.
const doctorPrincipal = "listener.principal"

// maxNamedRules bounds the rules the line names; the rest are counted.
const maxNamedRules = 8

// errOtherPolicy is a bundle file that no longer holds the policy the plane
// loaded.
var errOtherPolicy = errors.New("the bundle file no longer holds the policy that was loaded")

// standIn says where listener.principal.id acts as the caller of an
// enforcement API plane, whose requests name nobody, and which rules of the
// policy the plane loaded read it. It is a statement and never a failure; a
// policy whose rules cannot be read for it is unknown.
func (d *examination) standIn(context.Context) (string, string, string) {
	id := oneLine(d.cfg.Listener.PrincipalID)
	found := id + " stands in for the caller, whom the enforcement API does not authenticate, in " +
		"a policy's when.principal, the subject a decision point is asked about, the principal an approver is shown and the envelope a call's trail records; "
	ids, err := d.principalRules()
	switch {
	case err != nil:
		return verdictUnknown, doctorPrincipal, found + "whether a rule uses when.principal is unknown: " + err.Error()
	case len(ids) == 0:
		return verdictOK, doctorPrincipal, found + "no rule of the loaded policy uses when.principal"
	}
	named := strings.Join(ids[:min(len(ids), maxNamedRules)], ", ")
	if more := len(ids) - maxNamedRules; more > 0 {
		named += fmt.Sprintf(" and %d more", more)
	}
	return verdictOK, doctorPrincipal, found + fmt.Sprintf("%d rule(s) of the loaded policy use when.principal, each judged on %s whoever calls: %s", len(ids), id, named)
}

// principalRules is the ids of the loaded policy's rules with a
// when.principal group, in the document's order. A loaded policy keeps no
// document, so the bundle file is read again, and its bytes count only under
// the digest of the policy whose signature the plane verified.
func (d *examination) principalRules() ([]string, error) {
	if d.plane == nil {
		return nil, errors.New("no policy was loaded")
	}
	raw, err := readBounded(d.cfg.Resolve(d.cfg.Policy.BundleFile), policywatch.MaxBundleFileBytes)
	if err != nil {
		return nil, fmt.Errorf("policy.bundle_file: %w", err)
	}
	var b controlv1.PolicyBundle
	if err := proto.Unmarshal(raw, &b); err != nil || bundle.Digest(b.GetCanonical()) != d.plane.holder.Current().Ref().GetDigest() {
		return nil, fmt.Errorf("policy.bundle_file: %w", errOtherPolicy)
	}
	doc, _, err := rules.Parse(b.GetCanonical())
	if err != nil {
		return nil, fmt.Errorf("policy.bundle_file: %w", err)
	}
	var ids []string
	for _, r := range doc.Rules {
		if r.When.Principal != nil {
			ids = append(ids, r.ID)
		}
	}
	return ids, nil
}
