package formatcompat

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"

	"github.com/guardana/control/internal/approvals"
	"github.com/guardana/control/internal/policy"
	"github.com/guardana/control/internal/policy/rules"
	"github.com/guardana/control/internal/policycompare"
	"github.com/guardana/control/internal/policykey"
	"github.com/guardana/control/internal/policystate"
	"github.com/guardana/control/internal/trust"
)

func policyFormats() map[string]format {
	return map[string]format{
		"Policy document": {
			read:  bytesOf(func(b []byte) error { _, _, err := rules.Parse(b); return err }),
			names: map[string]error{"kind": rules.ErrAPIVersion},
		},
		"Freshness statement": {
			read: bytesOf(func(b []byte) error {
				env, err := policykey.ParseStatement(b)
				if err != nil {
					return err
				}
				_, err = policy.VerifyStatement(env, fixtureKeyring("signer"))
				return err
			}),
			names: map[string]error{"kind": policy.ErrStatementKind},
		},
		"Trust roster": {
			read: bytesOf(func(b []byte) error {
				env, err := trust.ParseFile(b)
				if err != nil {
					return err
				}
				_, err = trust.VerifyDocument(env, fixturePublic("root"))
				return err
			}),
			names: map[string]error{"kind": trust.ErrKind},
		},
		"Approval answer": {
			read:  bytesOf(func(b []byte) error { _, err := approvals.ReadAnswer(b); return err }),
			names: map[string]error{"kind": approvals.ErrAnswerKind},
		},
		"Policy case labels": {
			read: bytesOf(func(b []byte) error { _, err := policycompare.ReadLabels(b); return err }),
		},
		"Floor directories": {read: readFloors, versionFirst: &versionRule{member: "schema_version", refusal: policystate.ErrSchemaVersion}},
	}
}

// The ids the floor and statement fixtures name.
const (
	fixtureBundle  = "fc-bundle"
	fixtureTenant  = "fc-tenant"
	fixtureProject = "fc-project"
)

// floorReaders reads the one floor of a fixture's directory of each kind, as
// the kind's own reader does.
var floorReaders = map[string]func(ctx context.Context, dir string) error{
	"plane":  func(ctx context.Context, dir string) error { return readStoreFloor(ctx, dir, policystate.KindPlane) },
	"signer": func(ctx context.Context, dir string) error { return readStoreFloor(ctx, dir, policystate.KindSigner) },
	"authority": func(_ context.Context, dir string) error {
		_, err := policystate.ReadAuthority(dir, "fc-roster")
		return err
	},
	"route": func(_ context.Context, dir string) error {
		_, err := policystate.ReadRoute(dir, "fc-route")
		return err
	},
	"pause": func(_ context.Context, dir string) error {
		_, err := policystate.ReadPause(dir, fixtureTenant, fixtureProject)
		return err
	},
	"stops": func(_ context.Context, dir string) error {
		_, err := policystate.ReadStops(dir, fixtureTenant, fixtureProject)
		return err
	},
	"detector": func(ctx context.Context, dir string) error {
		_, err := policystate.ReadDetector(ctx, dir, policystate.DetectorScope{Detector: "fc-detector", Tenant: fixtureTenant, Project: fixtureProject})
		return err
	},
	"checkpoint": func(_ context.Context, dir string) error {
		_, err := policystate.ReadCheckpoint(dir, policystate.CheckpointScope{Plane: "fc-plane", Tenant: fixtureTenant, Project: fixtureProject})
		return err
	},
}

func readStoreFloor(ctx context.Context, dir string, kind policystate.Kind) (err error) {
	s, err := policystate.OpenContext(ctx, dir, kind)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, s.Close()) }()
	_, err = s.Record(ctx, fixtureBundle)
	return err
}

// readFloors reads a fixture holding one floor directory per kind, each
// under its kind's name. It answers as one reader only where every kind
// answers alike: all read, or each refused for its schema version. Any other
// outcome is an error that quotes no version, so neither a read- nor a
// refuse- fixture passes on some of its kinds.
func readFloors(dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	var held []string
	for _, e := range entries {
		held = append(held, e.Name())
	}
	kinds := slices.Sorted(maps.Keys(floorReaders))
	if !slices.Equal(held, kinds) {
		return fmt.Errorf("the fixture holds %q, want a floor directory of each kind %q", held, kinds)
	}
	var read []string
	var refused []error
	for _, k := range kinds {
		err := floorReaders[k](context.Background(), filepath.Join(dir, k))
		switch {
		case err == nil:
			read = append(read, k)
		case errors.Is(err, policystate.ErrSchemaVersion):
			refused = append(refused, fmt.Errorf("%s: %w", k, err))
		default:
			return fmt.Errorf("%s: %w", k, err)
		}
	}
	if len(read) > 0 && len(refused) > 0 {
		return fmt.Errorf("%q are read and the other kinds refused for their version", read)
	}
	return errors.Join(refused...)
}
