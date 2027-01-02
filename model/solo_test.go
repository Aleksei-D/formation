package model

import (
	"fmt"
	"os"
	"reflect"
	"testing"
	"time"
)

func personal(m *timeline, key string, at time.Duration, q soloRequest) event {
	v := m.version
	return event{ID: key, At: workAt(at), Operation: Operation{Intent: key, Expected: &v, Solo: &q}}
}
func TestSoloAC01(t *testing.T) {
	raw, err := os.ReadFile("testdata/solo-m5.json")
	if err != nil {
		t.Fatal(err)
	}
	r := runDocument(t, raw)
	auditBusiness(t, r.Journal, r.Receipts)
	if !reflect.DeepEqual(r, runDocument(t, []byte(encode(t, r.Input)))) {
		t.Fatal("replay")
	}
	p, b := r.Inventory.Profiles["A"], r.Inventory.Bakeries[0]
	if b.Bread != 4 || b.Grain != 0 || p.Experience != 1 || p.Wallet != 6 || b.Cash != 0 || p.Buyout != 39 || p.GrainRemaining != 3 {
		t.Fatal(r.Summary)
	}
	m, at := saleCut(t, r.Input, "prep24")
	if p = m.world.inventory.Profiles["A"]; p.roomPrice()-p.Wallet != 9 || p.WarehouseRemaining != 0 || len(m.world.inventory.board("A")) > 0 {
		t.Fatal(p)
	}
	m, at = saleCut(t, r.Input, "prep33")
	submit(t, m, roomAt("paid", at, m.version, quote("room", 6, 0, 0)), "accepted")
	if m.world.inventory.Profiles["A"].Wallet != 0 {
		t.Fatal(last(m))
	}
	q := soloRequest{Profile: "A", Action: "gather", Bakery: "owned/paid"}
	submit(t, m, personal(m, "field", at+1, q), "accepted")
	refuse(t, m, closeAt(m, "lost", at+2, "home"), "освободите")
	advanceTo(m, t, workAt(at+181*time.Second))
	refuse(t, m, personal(m, "again", at+182*time.Second, q), "зерно")
	auditBusiness(t, m.journal, m.receipts)
}
func TestSoloAC02(t *testing.T) {
	for _, lost := range []bool{false, true} {
		m := hireClock(t)
		const start = 5 * time.Nanosecond
		submit(t, m, prepare("study", "B", start, m.version, 10, 0, 0), "accepted")
		advanceTo(m, t, workAt(43*time.Second))
		h := post(m, time.Hour, 5)
		submit(t, m, hireEvent("post", 44*time.Second, m.version, h), "accepted")
		o := m.world.inventory.replacementBoard("B")[0]
		if o.Place != "post" {
			t.Fatal(o)
		}
		q := soloRequest{Action: "replace", Job: "study", Profile: "B", Offer: &o}
		if lost {
			submit(t, m, hireEvent("taken", 45*time.Second, m.version, acceptPlace(h, "post", "C")), "accepted")
			refuse(t, m, personal(m, "switch", 46*time.Second, q), "обновите")
			advanceTo(m, t, workAt(start+time.Minute))
		} else {
			e := personal(m, "switch", 46*time.Second, q)
			row := submit(t, m, e, "accepted")
			d := row.Changes.Solo.Draft
			if d.Work.NormalSteps != 7 || d.Remaining != 2*time.Second+start {
				t.Fatal(d)
			}
			e.At, e.ID = workAt(47*time.Second), "repeat"
			if submit(t, m, e, "accepted").Original != row.Position {
				t.Fatal("repeat")
			}
			advanceTo(m, t, workAt(286*time.Second))
			if p := m.world.inventory.Profiles["B"]; p.Draft == nil || p.Wallet != 5 || p.Buyout != 0 {
				t.Fatal(p)
			}
			refuse(t, m, prepare("extra", "B", 287*time.Second, m.version, 10, 0, 0), "недоступна")
			submit(t, m, personal(m, "continue", 288*time.Second, soloRequest{Action: "resume", Profile: "B", Job: "study"}), "accepted")
			advanceTo(m, t, workAt(302*time.Second+start))
		}
		p := m.world.inventory.Profiles["B"]
		if p.Buyout != 1 || p.Food.Elapsed != time.Minute || p.Draft != nil {
			t.Fatal(p)
		}
		auditBusiness(t, m.journal, m.receipts)
	}
	m := earn(t, 0)
	submit(t, m, personal(m, "train", 1, soloRequest{Profile: "A", Action: "train"}), "accepted")
	advanceTo(m, t, workAt(time.Minute+1))
	if p := m.world.inventory.Profiles["A"]; p.Exercises != 1 || p.Experience+p.Buyout+p.Wallet != 0 {
		t.Fatal(p)
	}
}
func TestSoloAC03(t *testing.T) {
	m, at := saleCut(t, pairRun(t, "sale").Input, "pair")
	h := post(m, at+time.Hour, 5)
	h.Pair = true
	submit(t, m, businessAt("reduce", at, m.version, businessRequest{Profile: "A", Bakery: h.Bakery, Withdraw: amount(5)}), "accepted")
	refuse(t, m, hireEvent("tryPair", at+1, m.version, h), "обеспечения")
	h.Pair = false
	submit(t, m, hireEvent("trySingle", at+2, m.version, h), "accepted")
	if m.world.inventory.ShiftObligations != 5 {
		t.Fatal(last(m))
	}
	auditBusiness(t, m.journal, m.receipts)
	m = earn(t, 2, "A")
	at = 2*time.Minute + 1
	b := m.world.inventory.Profiles["A"].Business
	submit(t, m, businessAt("cash", at, m.version, businessRequest{Profile: "A", Bakery: b, Deposit: amount(2)}), "accepted")
	submit(t, m, businessAt("stock", at+1, m.version, businessRequest{Profile: "A", Bakery: b, Purchase: &grainOrder{Price: 1, Quantity: 2, Total: 2}}), "accepted")
	q := soloRequest{Profile: "A", Bakery: b, Action: "bake"}
	for i := 0; i < 3; i++ {
		at += 5 * time.Minute
		submit(t, m, personal(m, fmt.Sprint("self", i), at, q), "accepted")
		advanceTo(m, t, workAt(at+4*time.Minute))
	}
	at += 5 * time.Minute
	h = post(m, at+time.Hour, 5)
	submit(t, m, hireEvent("fourth", at, m.version, h), "accepted")
	refuse(t, m, hireEvent("fifth", at+1, m.version, h), "обеспечения")
	refuse(t, m, personal(m, "own", at+2, q), "места")
	refuse(t, m, personal(m, "harvest", at+3, soloRequest{Profile: "A", Action: "gather", Bakery: b}), "места")
	submit(t, m, sellAt("home", at+4, m.version, saleRequest{Action: "home", Profile: "A", Bakery: b, Quantity: 4}), "accepted")
	auditBusiness(t, m.journal, m.receipts)
}
func TestSoloAC04(t *testing.T) {
	m := hireClock(t)
	h := post(m, time.Hour, 5)
	for i, id := range []string{"first", "other"} {
		submit(t, m, hireEvent(id, time.Duration(i+3), m.version, h), "accepted")
	}
	submit(t, m, hireEvent("accept", 5, m.version, acceptPlace(h, "first", "B")), "accepted")
	q := soloRequest{Profile: "A", Action: "pause", Bakery: h.Bakery}
	submit(t, m, personal(m, "pause", 6, q), "accepted")
	refuse(t, m, hireEvent("post", 7, m.version, h), "обеспечения")
	refuse(t, m, closeAt(m, "early", 8, "home"), "освободите")
	if m.world.inventory.ShiftObligations != 5 || m.world.inventory.Bakeries[0].WagesOnly != 10 {
		t.Fatal(last(m))
	}
	advanceTo(m, t, workAt(4*time.Minute+5))
	submit(t, m, closeAt(m, "close", 4*time.Minute+6, "home"), "accepted")
	inv := m.world.inventory
	if inv.Profiles["A"].Bread != 4 || inv.Profiles["A"].roomPrice() != 39 || inv.Profiles["B"].Wallet != 5 || inv.Sources.Withdrawals != 10 {
		t.Fatal(inv)
	}
	auditBusiness(t, m.journal, m.receipts)
}
func TestSoloPauseCollection(t *testing.T) {
	m, at, q := startBooking(t, "auto")
	submit(t, m, bookAt(m, "three", at+1, q), "accepted")
	stop := soloRequest{Profile: "A", Bakery: q.Bakery, Action: "pause"}
	submit(t, m, personal(m, "stop", at+2, stop), "accepted")
	inv := m.world.inventory
	if inv.Bookings+inv.ShiftObligations != 0 || inv.Profiles["D"].Wallet != 8 || inv.Bakeries[0].Cash != 10 || inv.Bakeries[0].Grain != 2 || len(inv.Collections) != 0 {
		t.Fatal(inv)
	}
	stop.Action = "restart"
	submit(t, m, personal(m, "back", at+3, stop), "accepted")
	advanceTo(m, t, q.Due)
	auditBusiness(t, m.journal, m.receipts)
}

func TestSoloGatherDuringShift(t *testing.T) {
	m, at := continueRun(t, bakeryRun(t, "m1").Input)
	h := post(m, at+time.Hour, 5)
	submit(t, m, hireEvent("vacancy", at, m.version, h), "accepted")
	submit(t, m, hireEvent("employee", at+1, m.version, acceptPlace(h, "vacancy", "B")), "accepted")
	b := m.world.inventory.Bakeries[0]
	if b.Grain != 0 || b.Bread != 0 || m.world.inventory.Shifts["vacancy"].Worker != "B" {
		t.Fatal(b)
	}
	refuse(t, m, personal(m, "harvest", at+2, soloRequest{Action: "gather", Profile: "A", Bakery: b.ID}), "партия")
	auditBusiness(t, m.journal, m.receipts)
}
