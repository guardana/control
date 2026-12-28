package operators

import (
	"testing"
	"testing/synctest"
)

// TestAPlaceGoesBackOnlyAfterItsSlot: a call that waited gives its slot back,
// which cannot finish yet. Its place among the calls that wait stays taken
// until the slot is back, or the next such call could hold a slot over the
// share.
func TestAPlaceGoesBackOnlyAfterItsSlot(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c, err := newCaller(Bounds{InFlight: 2})
		if err != nil {
			t.Fatal(err)
		}
		ctx := WaitForSlot(t.Context())
		giveBack, cause := c.take(ctx, ctx)
		if cause != CauseNone {
			t.Fatalf("take on an idle port: cause %q, want none", cause)
		}
		// The slot emptied under the call makes its giving back wait.
		<-c.slots
		go giveBack()
		synctest.Wait()
		if n := len(c.waiting); n != 1 {
			t.Errorf("%d places taken before the slot is back, want 1", n)
		}
		c.slots <- struct{}{}
		synctest.Wait()
		if places, slots := len(c.waiting), len(c.slots); places != 0 || slots != 0 {
			t.Errorf("%d places and %d slots taken once the call gave both back, want none", places, slots)
		}
	})
}
