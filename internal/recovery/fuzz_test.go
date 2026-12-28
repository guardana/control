package recovery_test

import (
	"errors"
	"testing"

	"github.com/guardana/control/internal/formatseeds"
	"github.com/guardana/control/internal/gatewayconfig"
	"github.com/guardana/control/internal/recovery"
)

// FuzzParseManifest: no input panics, and a manifest read renders to one
// that reads back to the same rendering, except a signed one that names no
// plane, which is read at 0.1 and never written.
func FuzzParseManifest(f *testing.F) {
	f.Add([]byte(manifestWith("0.1", goodEntry)))
	f.Add([]byte(manifestWith("0.1", "")))
	f.Add([]byte(signedManifestWith("0.1", "")))
	f.Add([]byte(`{}`))
	for _, b := range formatseeds.Files(f, "state-backup-manifest") {
		f.Add(b)
	}
	f.Fuzz(func(t *testing.T, raw []byte) {
		m, err := recovery.ParseManifest(raw)
		if err != nil {
			return
		}
		out, err := recovery.MarshalManifest(m)
		if m.Authority == gatewayconfig.AuthoritySigned && m.PlaneID == "" {
			if !errors.Is(err, recovery.ErrManifest) {
				t.Fatalf("a signed manifest naming no plane renders: %s, %v", out, err)
			}
			return
		}
		if err != nil {
			t.Fatalf("a manifest read does not render: %v", err)
		}
		back, err := recovery.ParseManifest(out)
		if err != nil {
			t.Fatalf("a rendering does not read back: %v", err)
		}
		again, err := recovery.MarshalManifest(back)
		if err != nil || string(again) != string(out) {
			t.Fatalf("the rendering moved: %v", err)
		}
	})
}
