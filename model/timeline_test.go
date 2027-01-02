package model

import (
	"reflect"
	"slices"
	"strings"
	"testing"
)

const (
	midnight = "2027-01-02T00:00:00Z"
	beforeT  = "2027-01-01T23:59:59.999999999Z"
	afterT   = "2027-01-02T00:00:00.000000001Z"
	laterT   = "2027-01-02T00:00:00.000000002Z"
)

func clock(t *testing.T, at string) *timeline {
	t.Helper()
	now, err := utc(at)
	if err != nil {
		t.Fatal(err)
	}
	return newTimeline(now, "M4", "2.0-rc.8")
}

func deadline(id, at string, people ...string) event {
	r := opening(people...).Open
	return event{ID: id, At: at, Operation: Operation{Intent: id, Open: &openingData{at, r.Applications, r.Draw}}}
}

func arrival(id, at, person string, version uint64) event {
	return event{ID: id, At: at, Operation: Operation{Intent: id, Expected: &version, Join: &person}}
}

func deliver(m *timeline, t *testing.T, events ...event) {
	t.Helper()
	for _, e := range events {
		if status, err := m.register(e); err != nil || status != "registered" {
			t.Fatal(e, status, err)
		}
	}
}

func advanceTo(m *timeline, t *testing.T, at string) {
	t.Helper()
	if err := m.advance(at); err != nil {
		t.Fatal(err)
	}
}

func TestClockBoundaries(t *testing.T) {
	m := clock(t, "2027-01-01T23:59:59.999999998Z")
	deliver(m, t, arrival("later", laterT, "D", 1), deadline("start", midnight, "A"))
	for _, step := range []struct {
		at    string
		count int
	}{
		{beforeT, 0}, {midnight, 1}, {midnight, 1}, {afterT, 1}, {laterT, 2},
	} {
		advanceTo(m, t, step.at)
		if m.timestamp() != step.at || len(m.journal) != step.count || len(m.pending) != 2-step.count ||
			(m.world.opening == nil) != (step.count == 0) || m.version != uint64(step.count) {
			t.Fatalf("%s: %+v", step.at, m)
		}
	}
	if m.journal[0].At != midnight || m.journal[1].At != laterT {
		t.Fatal(m.journal)
	}

	m = clock(t, beforeT)
	deliver(m, t, deadline("third", laterT), deadline("second", afterT), deadline("first", midnight))
	advanceTo(m, t, "2027-01-03T00:00:00Z")
	for i, at := range []string{midnight, afterT, laterT} {
		if m.journal[i].At != at || m.journal[i].Before != uint64(min(i, 1)) || m.journal[i].After != 1 {
			t.Fatal(m.journal)
		}
	}
}

func TestClockReject(t *testing.T) {
	m := clock(t, midnight)
	first := deadline("open", midnight, "C")
	deliver(m, t, first, arrival("next", laterT, "D", 1))
	if m.world.opening != nil || len(m.journal) != 0 {
		t.Fatal("executed before advance")
	}
	advanceTo(m, t, midnight)
	snapshot := func() string {
		return encode(t, []any{m.timestamp(), m.version, m.pending, m.world.inventory, m.journal, m.receipts, m.registered})
	}
	want := snapshot()
	for _, at := range []string{beforeT, "bad", "2027-01-02T00:00:00.0000000001Z", "2027-01-02T00:00:00+00:00", "2027-01-02T00:00:00,1Z"} {
		if m.advance(at) == nil || snapshot() != want {
			t.Fatal("advance", at)
		}
		if _, err := m.register(arrival("bad", at, "A", 1)); err == nil || snapshot() != want {
			t.Fatal("register", at)
		}
	}
	for _, bad := range []event{arrival("closed", midnight, "A", 1), arrival("open", beforeT, "D", 2),
		{ID: "late", At: laterT, Operation: Operation{Intent: "retroactive", Open: first.Open}}} {
		if _, err := m.register(bad); err == nil || snapshot() != want {
			t.Fatal(bad)
		}
	}
	if s, err := m.register(first); s != "duplicate" || err != nil || snapshot() != want {
		t.Fatal(s, err)
	}
	advanceTo(m, t, midnight)
	if snapshot() != want {
		t.Fatal("equal advance changed state")
	}
}

func TestOrder(t *testing.T) {
	for _, commands := range [][]string{{"K1", "K2"}, {"K2", "K1"}} {
		m := clock(t, beforeT)
		s1, s2 := deadline("S1", midnight), deadline("S2", midnight)
		// A second empty opening is refused. Neither deadline grants assets.
		deliver(m, t, arrival(commands[0], midnight, "D", 1), s1, arrival(commands[1], midnight, "D", 1), s2)
		if s, err := m.register(s1); s != "duplicate" || err != nil {
			t.Fatal(s, err)
		}
		if _, err := m.register(deadline("S1", midnight, "A")); err == nil || !strings.Contains(err.Error(), "события") {
			t.Fatal(err)
		}
		advanceTo(m, t, midnight)
		if len(m.journal) != 4 || m.world.inventory.Sources != (sources{}) {
			t.Fatal(m.journal)
		}
		for i, id := range []string{"S1", "S2", commands[0], commands[1]} {
			row := m.journal[i]
			if row.ID != id || row.Position != i+1 || row.Registration != []int{2, 4, 1, 3}[i] || row.Status != []string{"accepted", "rejected", "accepted", "rejected"}[i] {
				t.Fatalf("step %d: %+v", i+1, row)
			}
		}
	}
}

// Observe dequeue order without invoking any world operations. There is
// deliberately no such event type in the public scenario format.
func TestOrderControl(t *testing.T) {
	for _, ids := range [][]string{{"K1", "K2"}, {"K2", "K1"}} {
		m := clock(t, beforeT)
		deliver(m, t, arrival(ids[0], midnight, "D", 1), deadline("S1", midnight),
			arrival(ids[1], midnight, "E", 1), deadline("S2", midnight))
		m.order()
		for i, id := range []string{"S1", "S2", ids[0], ids[1]} {
			if m.pending[i].Event.ID != id {
				t.Fatalf("position %d expected %s", i+1, id)
			}
		}
		if m.world.opening != nil || len(m.journal) != 0 {
			t.Fatal("unexpected effect")
		}
	}
}

func TestJournalRejectedOpening(t *testing.T) {
	m := clock(t, beforeT)
	bad := deadline("bad", midnight, "A", "B", "C")
	bad.Open.Draw = []uint32{}
	conflict := deadline("conflict", midnight, "A", "B", "C")
	conflict.Intent = bad.Intent
	ok := deadline("new", afterT, "A", "B", "C")
	repeat := bad
	repeat.ID, repeat.At = "repeat", laterT
	deliver(m, t, bad, conflict, ok, repeat, deadline("another", laterT))
	advanceTo(m, t, midnight)
	if m.version != 0 || m.world.opening != nil || m.journal[1].Status != "conflict" || len(m.receipts) != 1 || m.receipts[0].Error != "недостаточно данных для жеребьёвки" {
		t.Fatal(m.journal)
	}
	original := encode(t, m.receipts[0])
	advanceTo(m, t, laterT)
	if len(m.receipts) != 3 || m.version != 1 || encode(t, m.receipts[0]) != original || m.journal[3].Error != m.journal[0].Error ||
		m.journal[3].Original != 1 || m.journal[4].Status != "rejected" || m.world.opening.ID != "new" ||
		m.world.inventory.Sources.OpeningCoins != 30 || m.journal[0].Inventory.Profiles != nil {
		t.Fatal(m.journal)
	}
}

func TestJournalOpeningReplay(t *testing.T) {
	for _, ids := range [][]string{{}, {"A", "B"}} {
		m := clock(t, beforeT)
		first := deadline("open", midnight, ids...)
		again := first
		again.ID, again.At = "again", afterT
		deliver(m, t, first, again)
		advanceTo(m, t, laterT)
		if len(m.receipts) != 1 || m.receipts[0].Opening == nil ||
			!slices.Equal(m.receipts[0].Opening.Winners, ids) || len(m.journal) != 2 ||
			m.journal[1].Original != 1 || m.journal[1].Status != "accepted" || m.version != 1 ||
			m.world.inventory.Sources != (sources{OpeningCoins: 15 * len(ids), OpeningGrain: 3 * len(ids)}) {
			t.Fatal(m.journal)
		}
	}
}

func TestJournalIntents(t *testing.T) {
	m := clock(t, beforeT)
	start := deadline("start", midnight, "C")
	join := arrival("join", midnight, "D", 1)
	stale := arrival("stale", midnight, "E", 0)
	deliver(m, t, join, start, stale)
	advanceTo(m, t, midnight)
	if len(m.journal) != 3 || m.journal[2].Status != "rejected" || m.journal[2].Error == "" || m.version != 2 {
		t.Fatal(m.journal)
	}
	past := encode(t, m.journal)
	prior := encode(t, m.receipts)
	leave := arrival("leave", afterT, "C", 2)
	leave.Leave, leave.Join = leave.Join, nil
	join.ID = "again"
	join.At = afterT
	stale.ID = "stale-again"
	stale.At = afterT
	changed := arrival("version", afterT, "D", 3)
	changed.Intent = join.Intent
	cross := leave
	cross.ID, cross.Intent = "cross", join.Intent
	lookup := start
	lookup.ID, lookup.At = "receipt", afterT
	deliver(m, t, leave, join, stale, changed, cross, lookup, arrival("noop", afterT, "D", 3))
	advanceTo(m, t, afterT)
	if encode(t, m.journal[:3]) != past || encode(t, m.receipts[:3]) != prior || !m.world.inventory.Profiles["C"].Away ||
		m.journal[0].Inventory.Profiles["C"].Away || !slices.Equal(m.receipts[0].Opening.Winners, []string{"C"}) {
		t.Fatal("history changed")
	}
	// The opening lookup is a deadline even when registered after the commands.
	if m.version != 3 || len(m.receipts) != 5 || len(m.journal) != 10 ||
		m.journal[3].Original != 1 || m.journal[3].After != 2 || m.journal[4].Changes.Presence == nil {
		t.Fatal(m.journal)
	}
	for i, status := range []string{"accepted", "rejected", "conflict", "conflict", "accepted"} {
		row := m.journal[5+i]
		if row.Status != status || row.Before != 3 || row.After != 3 || row.Original != []int{2, 3, 2, 2, 0}[i] ||
			!reflect.DeepEqual(row.Inventory, m.world.inventory) || !reflect.DeepEqual(row.Changes, changes{}) {
			t.Fatalf("step %d: %+v", 6+i, row)
		}
	}
}

func TestJournalPresenceHistory(t *testing.T) {
	m := clock(t, beforeT)
	leave := arrival("away", midnight, "C", 1)
	leave.Leave, leave.Join = leave.Join, nil
	join := arrival("in", afterT, "D", 2)
	repeat := leave
	repeat.ID, repeat.At = "retry", laterT
	deliver(m, t, deadline("start", midnight, "C"), leave, join, repeat, arrival("old", laterT, "E", 1))
	advanceTo(m, t, laterT)
	for i, row := range m.journal {
		p := row.Inventory.Profiles["C"]
		_, joined := row.Inventory.Profiles["D"]
		if p.Away != (i > 0) || p.Business != "bakery-1" || joined != (i >= 2) ||
			row.After != []uint64{1, 2, 3, 3, 3}[i] || row.Inventory.Sources != (sources{OpeningCoins: 15, OpeningGrain: 3}) {
			t.Fatalf("step %d: %+v", i+1, row)
		}
	}
	if len(m.journal) != 5 || m.journal[3].Original != 2 || m.journal[4].Error == "" || len(m.receipts) != 4 {
		t.Fatal(m.journal)
	}
}
