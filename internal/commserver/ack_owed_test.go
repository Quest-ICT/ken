package commserver

import (
	"strings"
	"testing"

	"github.com/Quest-ICT/ken/internal/comm"
)

// A poll names what the caller was handed and has not acknowledged, in every scope, and stops
// naming it once it is acked.
func TestPollNamesWhatItIsOwedAnAckFor(t *testing.T) {
	sess, _, ctx := dirHarness(t)
	seedRoom(t, "ops", "s:"+dirStation, "s:sender-station")
	sender := stationBoundEndpoint(t, "sender-station")
	me, err := dirMailbox(t, ctx)
	if err != nil {
		t.Fatal(err)
	}
	linkedTo(t, dirComm, me, sender)

	if p := callPoll(t, sess, ctx, nil); len(p.AckOwed) != 0 || p.AckOwedTotal != 0 || p.AckNote != "" {
		t.Fatalf("nothing was ever delivered, yet the poll asks for acks: %+v %q", p.AckOwed, p.AckNote)
	}
	direct, err := dirComm.SendToStation(ctx, sender, dirStation, "a body that must not be repeated in the list", comm.SendOpts{})
	if err != nil {
		t.Fatal(err)
	}
	room, err := dirComm.SendToRoom(ctx, sender, "ops", "room one", comm.SendOpts{})
	if err != nil {
		t.Fatal(err)
	}

	first := callPoll(t, sess, ctx, nil)
	if len(first.Messages) != 2 || first.AckOwedTotal != 2 || len(first.AckOwed) != 2 {
		t.Fatalf("messages=%d ack_owed_total=%d ack_owed=%d, want 2, 2 and 2",
			len(first.Messages), first.AckOwedTotal, len(first.AckOwed))
	}
	if !strings.Contains(first.AckNote, "comm_ack") || !strings.Contains(first.AckNote, "2 message(s)") {
		t.Fatalf("ack_note must carry the count and the remedy: %q", first.AckNote)
	}

	// A SCOPED POLL HIDES THE OTHER CONVERSATION'S MAIL, NOT ITS DEBT.
	scoped := callPoll(t, sess, ctx, map[string]any{"scope": "r:ops"})
	if len(scoped.Messages) != 1 || scoped.AckOwedTotal != 2 {
		t.Fatalf("scoped poll: messages=%d ack_owed_total=%d, want 1 and 2", len(scoped.Messages), scoped.AckOwedTotal)
	}

	if n, err := dirComm.Ack(ctx, me, direct.MessageID); err != nil || n != 1 {
		t.Fatalf("ack: %d, %v", n, err)
	}
	after := callPoll(t, sess, ctx, nil)
	if len(after.AckOwed) != 1 || after.AckOwed[0].MessageID != room.MessageID || after.AckOwedTotal != 1 {
		t.Fatalf("after acking one: %+v total %d, want only the room message", after.AckOwed, after.AckOwedTotal)
	}
	if got := after.AckOwed[0]; got.Scope != "r:ops" || got.DeliveryCount != 3 || got.FirstDeliveredAt == "" || got.From == "" {
		t.Fatalf("the entry does not say what it is about: %+v", got)
	}
	if n, err := dirComm.Ack(ctx, me, room.MessageID); err != nil || n != 1 {
		t.Fatalf("ack: %d, %v", n, err)
	}
	if done := callPoll(t, sess, ctx, nil); len(done.AckOwed) != 0 || done.AckNote != "" {
		t.Fatalf("everything is acked and the poll still asks: %+v %q", done.AckOwed, done.AckNote)
	}
}

func TestTheAckNoteSaysWhenItsListIsCut(t *testing.T) {
	if n := ackNote(3, 3); strings.Contains(n, "oldest") {
		t.Errorf("a complete list called itself cut: %q", n)
	}
	if n := ackNote(40, 25); !strings.Contains(n, "40 message(s)") || !strings.Contains(n, "25 oldest") {
		t.Errorf("a cut list must give the total and say so: %q", n)
	}
}
