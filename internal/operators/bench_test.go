package operators_test

import (
	"slices"
	"testing"
	"time"

	"github.com/guardana/control/internal/operators"
)

// BenchmarkASignedLookupPair is one signed answer authenticated and then
// authorized, two lookups of a roster file and a floor that do not change.
func BenchmarkASignedLookupPair(b *testing.B) {
	w := newWorld(b, standard())
	authn, authz := authenticator(b, w.roster, operators.Bounds{}), authorizer(b, w.roster, operators.Bounds{})
	env, req := answer(b, "alice"), approve("t1", "A")
	samples := make([]time.Duration, 0, 1024)
	for b.Loop() {
		start := time.Now()
		got := authz.Authorize(b.Context(), authn.Authenticate(b.Context(), operators.ActApprove, env), req)
		samples = append(samples, time.Since(start))
		if got.State() != operators.PermPermitted {
			b.Fatalf("the pair is not permitted: %q", got.Cause())
		}
	}
	slices.Sort(samples)
	at := func(p float64) float64 { return float64(samples[int(p*float64(len(samples)-1))].Nanoseconds()) }
	b.ReportMetric(at(0.50), "p50-ns/op")
	b.ReportMetric(at(0.99), "p99-ns/op")
}
