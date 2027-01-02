package model

import (
	"os"
	"reflect"
	"testing"
	"time"
)

func raceInput(t *testing.T) scenario {
	data, err := os.ReadFile("testdata/race-m8.json")
	if err != nil {
		t.Fatal(err)
	}
	return runDocument(t, data).Input
}
func TestRaceAC01(t *testing.T) {
	for _, reverse := range []bool{false, true} {
		in := raceInput(t)
		n := len(in.Actions) - 4
		a := in.Actions[n:]
		win, lose := "B", "C"
		if reverse {
			a[0], a[1] = a[1], a[0]
			win, lose = lose, win
		}
		retry := *a[0].Register
		retry.ID = "retry"
		a[2].Register = &retry
		r := runDocument(t, []byte(encode(t, in)))
		if !reflect.DeepEqual(r, runDocument(t, []byte(encode(t, r.Input)))) {
			t.Fatal("replay")
		}
		tail := r.Journal[len(r.Journal)-3:]
		p := r.Inventory.Profiles
		if tail[0].Changes.Trial.Payment != 2 || tail[1].Status != "rejected" || tail[2].Original != tail[0].Position || p[win].Bread != 1 || p[win].Wallet != 0 || p[lose].Wallet != 2 || p[lose].Bread != 0 || p["A"].Trial.Revenue != 2 || p["A"].Wallet != 2 || trialLeft(p["A"]) != 3 {
			t.Fatal(tail)
		}
		auditBusiness(t, r.Journal, r.Receipts)
	}
}
func TestRaceAC02(t *testing.T) {
	r := exchangeRun(t, "m15")
	m, at := continueRun(t, r.Input)
	e := pick("fast", at, m.version, "B", r.Board["B"][0], 1, 1)
	x := submit(t, m, e, "accepted")
	e.ID, e.At = "otherDevice", workAt(at+time.Second)
	if submit(t, m, e, "accepted").Original != x.Position {
		t.Fatal("lost reply")
	}
	end := at + 190*time.Second
	advanceTo(m, t, workAt(end-1))
	if m.world.inventory.Shifts["short"].Progress != 39 {
		t.Fatal(last(m))
	}
	submit(t, m, tap("final", "B", "short", 1, end, m.version), "rejected")
	paid := m.journal[len(m.journal)-2]
	p := m.world.inventory.Profiles["B"]
	if paid.At != workAt(end) || paid.Changes.Shift.Action != "paid" || p.Food.Spent != 1 || p.Satiety != 1 || p.Wallet != 8 || p.Experience != 2 || m.world.inventory.Bakeries[0].Bread != 4 || m.world.inventory.ShiftObligations != 9 {
		t.Fatal(paid)
	}
	auditBusiness(t, m.journal, m.receipts)
}
func TestRaceAC03(t *testing.T) {
	m := earn(t, 5)
	at := 5*time.Minute + 1
	e := startOrder("six", "A", at, m.version)
	deliver(m, t, e, startOrder("linked", "A", at, m.version))
	advanceTo(m, t, e.At)
	if last(m).Status != "rejected" || m.world.inventory.Reserved != 1 {
		t.Fatal(last(m))
	}
	advanceTo(m, t, workAt(quotaPeriod-2))
	refuse(t, m, startOrder("tooSoon", "A", quotaPeriod-1, m.version), "квота")
	e.ID, e.At = "retry", workAt(quotaPeriod)
	if submit(t, m, e, "accepted").Original == 0 || m.world.inventory.Profiles["A"].WarehouseRemaining != 1 {
		t.Fatal(last(m))
	}
	submit(t, m, startOrder("fresh", "A", quotaPeriod+1, m.version), "accepted")
	if p := m.world.inventory.Profiles["A"]; p.Wallet != 6 || p.WarehouseRemaining != 0 || p.Warehouse.Releases[0].Job != "w1" {
		t.Fatal(p)
	}
	auditBusiness(t, m.journal, m.receipts)
}
func TestRaceAC04(t *testing.T) {
	m := funded(t)
	at := trialT
	for _, id := range []string{"A", "B"} {
		submit(t, m, trialEvent("oven"+id, at, m.version, trialOps{Rent: &id}), "accepted")
		at++
	}
	at += 4 * time.Minute
	advanceTo(m, t, workAt(at))
	for _, id := range []string{"A", "B"} {
		at++
		submit(t, m, trialEvent("lot"+id, at, m.version, trialOps{List: &listing{portion{id, "oven" + id, 3}, 2}}), "accepted")
		at++
		submit(t, m, trialEvent("home"+id, at, m.version, trialOps{Home: &portion{id, "oven" + id, 1}}), "accepted")
	}
	at += time.Hour
	advanceTo(m, t, workAt(at))
	for _, p := range m.world.inventory.Profiles {
		if p.Bread != 1 || p.Trial.Revenue != 0 || p.Wallet != 4 {
			t.Fatal(p)
		}
	}
	at++
	submit(t, m, prepare("use", "B", at, m.version, 10, 1, 1), "accepted")
	at += 10 * time.Second
	advanceTo(m, t, workAt(at))
	at++
	submit(t, m, prepare("rest", "B", at, m.version, 10, 1, 0), "accepted")
	at += 10 * time.Second
	advanceTo(m, t, workAt(at))
	if p := m.world.inventory.Profiles["B"]; p.Bread+p.Satiety != 0 {
		t.Fatal(p)
	}
	submit(t, m, trialEvent("choice", at+1, m.version, trialOps{Buy: &purchase{lotRef{"B", "lotA", 1}, "A", 2, 1}}), "accepted")
	a := m.world.inventory.Profiles["A"]
	if a.Wallet != 6 || a.Trial.Revenue != 2 || m.world.inventory.Profiles["B"].Bread != 1 || a.roomPrice()+6 <= a.Wallet {
		t.Fatal(a)
	}
	auditBusiness(t, m.journal, m.receipts)
}
