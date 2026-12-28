package comm

import (
	"context"
	"testing"
)

// UnackedFor lists delivered-but-unacked mail only: not queued mail, which nobody has been
// handed, and not expired mail, which no poll sends again. Oldest first, and the total survives
// the limit.
func TestUnackedForListsOnlyWhatWillBeSentAgain(t *testing.T) {
	st := newStore(t, DefaultLimits())
	ctx := context.Background()
	a, b, peer := pair(t, st)
	var ids []string
	for _, body := range []string{"one", "two", "three"} {
		m, err := st.SendToStation(ctx, a, peer, body, SendOpts{})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, m.MessageID)
	}
	if got, total, err := st.UnackedFor(ctx, b, 10); err != nil || total != 0 || len(got) != 0 {
		t.Fatalf("queued mail was reported as owed: %v total %d, %v", got, total, err)
	}
	if _, err := st.Poll(ctx, b, 10); err != nil {
		t.Fatal(err)
	}
	got, total, err := st.UnackedFor(ctx, b, 2)
	if err != nil || total != 3 || len(got) != 2 {
		t.Fatalf("got %d of %d, %v, want 2 of 3", len(got), total, err)
	}
	if got[0].MessageID != ids[0] || got[1].MessageID != ids[1] {
		t.Fatalf("not oldest first: %+v", got)
	}
	if _, total, err := st.UnackedFor(ctx, a, 10); err != nil || total != 0 {
		t.Fatalf("the SENDER owes nothing: total %d, %v", total, err)
	}
	if _, err := st.Ack(ctx, b, ids[0]); err != nil {
		t.Fatal(err)
	}
	if _, total, _ := st.UnackedFor(ctx, b, 10); total != 2 {
		t.Fatalf("after one ack: %d, want 2", total)
	}
	if _, err := st.W.ExecContext(ctx,
		`UPDATE message SET expires_at=strftime('%Y-%m-%dT%H:%M:%fZ','now','-1 second')`); err != nil {
		t.Fatal(err)
	}
	if _, total, _ := st.UnackedFor(ctx, b, 10); total != 0 {
		t.Fatalf("expired mail is still reported as owed: %d", total)
	}
}
