package model

import (
	"os"
	"reflect"
	"testing"
	"time"
)

func recoverAt(t *testing.T, in scenario, stop func(scheduled) bool, retryID string) {
	t.Helper()
	want, err := simulate(in)
	if err != nil {
		t.Fatal(err)
	}
	m := clock(t, in.Initial)
	m.warehouse, m.exchange = true, true
	m.name, m.rules = in.World, in.Rules
	for _, a := range in.Actions {
		if a.Register != nil {
			deliver(m, t, *a.Register)
		}
	}
	m.order()
	for len(m.pending) > 0 && !stop(m.pending[0]) {
		m.executeNext()
	}
	if len(m.pending) == 0 || len(m.journal) == 0 {
		t.Fatal("missing interruption", retryID)
	}
	pos := len(m.journal)
	prior := m.checkpoint()
	torn := m.stage()
	torn.state.pending = torn.state.pending[1:]
	torn.committed = true
	if _, err := torn.restore(); err == nil {
		t.Fatal("dequeued without result", retryID)
	}
	for _, damage := range []func(*timeline){
		func(s *timeline) { s.pending = s.pending[1:] },
		func(s *timeline) { s.pending[0].when = s.pending[0].when.Add(1) },
		func(s *timeline) { delete(s.registered, retryID) },
		func(s *timeline) { s.serial++ },
	} {
		broken := m.checkpoint()
		damage(&broken.state)
		if _, err := broken.restore(); err == nil {
			t.Fatal("damaged queue or ledger accepted", retryID)
		}
	}
	// Simulate an interrupted write between inventory and receipt.
	pending, err := prior.processNext()
	if err != nil || len(pending.state.journal) != pos+1 || pending.state.version != m.version+1 {
		t.Fatal("no change", retryID, err)
	}
	pending.state.receipts = pending.state.receipts[:len(m.receipts)]
	if _, err = pending.restore(); err == nil {
		t.Fatal("partial commit accepted")
	}
	pending.committed = true
	if _, err = pending.restore(); err == nil {
		t.Fatal("missing receipt")
	}
	m = nil
	pending = nil
	resumed, err := prior.restore()
	if err != nil || len(resumed.journal) != pos || !reflect.DeepEqual(resumed.world.inventory, want.Journal[pos-1].Inventory) {
		t.Fatal("uncommitted movement", err)
	}
	next, err := prior.processNext()
	if err != nil {
		t.Fatal(err)
	}
	committed := next.state.checkpoint()
	next = nil
	// Lost acknowledgement after publication. Recover without re-registering.
	after, err := committed.restore()
	if err != nil || !reflect.DeepEqual(last(after), want.Journal[pos]) {
		t.Fatal("lost record", err)
	}
	for _, restored := range []*timeline{resumed, after} {
		advanceTo(restored, t, want.Clock)
		if !reflect.DeepEqual(restored.journal, want.Journal) || !reflect.DeepEqual(restored.receipts, want.Receipts) || !reflect.DeepEqual(restored.pending, want.Queue) || !reflect.DeepEqual(restored.world.inventory, want.Inventory) || restored.version != want.State {
			t.Fatal("recovery diverged", in.World, retryID, pos)
		}
		retry, ok := restored.registered[retryID]
		if !ok {
			t.Fatal("missing intent")
		}
		original := restored.first[retry.Intent]
		retry.ID = "secondDevice"
		retry.At = restored.now.Add(1).Format(time.RFC3339Nano)
		row := submit(t, restored, retry, "accepted")
		if row.Original != original+1 || row.After != want.State || !reflect.DeepEqual(restored.receipts, want.Receipts) || !reflect.DeepEqual(restored.world.inventory, want.Inventory) {
			t.Fatal("duplicate movement")
		}
		auditBusiness(t, restored.journal, restored.receipts)
	}
	t.Log(in.World, "committed prefix", pos, "next", want.Journal[pos].ID, "final version", want.State)
}

func TestRecovery(t *testing.T) {
	for _, tc := range []struct{ file, cmd, at, retry string }{
		{"race-m8", "orderB", "", "orderB"},
		{"booking-59", "auto", "", "auto"},
		{"booking-59", "book3", "", "book3"},
		{"booking-59", "", "2027-01-08T01:41:59Z", "take"},
		{"booking-60", "", "2027-01-08T01:38:00Z", "auto"},
		{"meal-m16", "fast1", "", "fast1"},
		{"meal-m16", "", "2027-01-02T00:06:20Z", "fast1"},
	} {
		raw, err := os.ReadFile("testdata/" + tc.file + ".json")
		if err != nil {
			t.Fatal(err)
		}
		in := runDocument(t, raw).Input
		recoverAt(t, in, func(s scheduled) bool {
			if tc.cmd != "" {
				return s.Event != nil && s.Event.ID == tc.cmd
			}
			return s.Deadline != nil && s.Deadline.At == tc.at
		}, tc.retry)
	}
}
func TestRecoveryHiringOrder(t *testing.T) {
	for _, ids := range [][2]string{{"B", "C"}, {"C", "B"}} {
		m := hireClock(t)
		h := post(m, time.Hour, 5)
		submit(t, m, hireEvent("post", 3, m.version, h), "accepted")
		for _, id := range ids {
			deliver(m, t, hireEvent("claim"+id, 4, m.version, acceptPlace(h, "post", id)))
		}
		c := m.checkpoint()
		stage, err := c.processNext()
		if err != nil {
			t.Fatal(err)
		}
		m, err = stage.state.checkpoint().restore()
		if err != nil {
			t.Fatal(err)
		}
		advanceTo(m, t, workAt(4*time.Minute+4))
		inv := m.world.inventory
		if inv.Profiles[ids[0]].Wallet != 5 || inv.Profiles[ids[1]].Wallet != 0 || inv.Bakeries[0].WagesOnly != 10 || inv.Bakeries[0].Bread != 4 || inv.ShiftObligations != 0 || m.journal[6].Status != "rejected" {
			t.Fatal(last(m))
		}
		auditBusiness(t, m.journal, m.receipts)
	}
}
