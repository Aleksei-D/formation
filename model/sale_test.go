package model

import (
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"
)

func salesInput(t *testing.T) scenarioResult {
	data, err := os.ReadFile("testdata/sales-m2.json")
	if err != nil {
		t.Fatal(err)
	}
	r := runDocument(t, data)
	for _, a := range r.Actions {
		if a.Error != "" {
			t.Fatal(a)
		}
	}
	return r
}

func TestSalesAC01And02(t *testing.T) {
	r := salesInput(t)
	if !strings.Contains(r.Summary, "Всего продано порций 3, фактическая выручка 6.") {
		t.Fatal(r.Summary)
	}
	if r.State != 993 || len(r.Journal) != 993 || !reflect.DeepEqual(r, runDocument(t, []byte(encode(t, r.Input)))) {
		t.Fatal("replay")
	}
	for _, row := range [][7]int{
		{903, 6, 0, 0, 8, 0, 14}, {906, 0, 5, 0, 8, 0, 13}, {946, 0, 0, 5, 8, 4, 13}, {949, 4, 0, 5, 4, 2, 13}, {950, 6, 0, 5, 2, 1, 13}, {953, 0, 5, 5, 2, 1, 12}, {993, 0, 0, 10, 2, 5, 12},
	} {
		v := r.Journal[row[0]-1].Inventory
		b := v.Bakeries[0]
		if b.Cash != row[1] || v.ShiftObligations != row[2] || v.Profiles["B"].Wallet != row[3] || v.Profiles["C"].Wallet != row[4] || b.Bread != row[5] || v.Sources.WarehouseCoins-v.Sources.Withdrawals != row[6] || b.WagesOnly+v.Fund+v.Reserved+v.Bookings+v.Profiles["A"].Wallet+b.Grain != 0 {
			t.Fatal(row, v)
		}
		if row[2] > 0 && len(v.Shifts) != 1 {
			t.Fatal(row)
		}
	}
	if r.Inventory.Profiles["C"].Bread != 3 || r.Inventory.listed("owned/shop") != 1 || r.Inventory.Profiles["B"].Experience != 2 {
		t.Fatal(r.Summary)
	}
	auditBusiness(t, r.Journal, r.Receipts)
	m, at := saleCut(t, r.Input, "sold3")
	submit(t, m, grainAt(m, "early", at, 1), "accepted")
	refuse(t, m, hireEvent("short", at+1, m.version, post(m, at+time.Hour, 5)), "обеспечения")
	if m.world.inventory.Bakeries[0].Cash != 3 {
		t.Fatal(last(m))
	}
	auditBusiness(t, m.journal, m.receipts)
}
func saleCut(t *testing.T, in scenario, stop string) (*timeline, time.Duration) {
	for i, a := range in.Actions {
		if a.Register != nil && a.Register.ID == stop {
			in.Actions = append(in.Actions[:i:i], action{Advance: &a.Register.At})
			return continueRun(t, in)
		}
	}
	t.Fatal(stop)
	return nil, 0
}
func sellAt(id string, at time.Duration, v uint64, r saleRequest) event {
	return event{ID: id, At: workAt(at), Operation: Operation{Intent: id, Expected: &v, Sale: &r}}
}
func buyRoll(n, price, left int, version uint64) saleRequest {
	return saleRequest{Profile: "C", Action: "buy", Bakery: "owned/shop", Lot: "shelf", Quantity: n, Price: price, Total: amount(n * price), Balance: amount(left), Version: version}
}
func TestSalesAC03(t *testing.T) {
	r := salesInput(t)
	m, at := saleCut(t, r.Input, "sold1")
	home := saleRequest{Action: "home", Bakery: "owned/shop", Profile: "A", Quantity: 1}
	self := buyRoll(1, 2, 6, 1)
	self.Profile = "A"
	wrong := buyRoll(1, 2, 6, 1)
	wrong.Total = amount(1)
	foreign := saleRequest{Action: "unlist", Bakery: "owned/shop", Profile: "B", Lot: "shelf", Version: 1}
	for i, q := range []saleRequest{home, self, wrong, foreign, buyRoll(1, 2, 5, 1), buyRoll(1, 1, 7, 1), buyRoll(5, 2, 0, 1), buyRoll(1, 2, 6, 2)} {
		refuse(t, m, sellAt(fmt.Sprint("bad", i), at, m.version, q), "")
		at++
	}
	price := saleRequest{Action: "reprice", Bakery: "owned/shop", Profile: "A", Lot: "shelf", Version: 1, Price: 3}
	submit(t, m, sellAt("change", at, m.version, price), "accepted")
	refuse(t, m, sellAt("poor", at+1, m.version, buyRoll(3, 3, 0, 2)), "сумму")
	e := sellAt("two-at-once", at+2, m.version, buyRoll(2, 3, 2, 2))
	original := submit(t, m, e, "accepted")
	if original.Changes.Sale.Payment != 6 || original.Inventory.Bakeries[0].Cash != 6 || original.Inventory.Profiles["C"].Bread != 2 {
		t.Fatal(original)
	}
	submit(t, m, eatBread("meal", "C", at+3, m.version), "accepted")
	e.ID, e.At = "retry", workAt(at+4)
	if submit(t, m, e, "accepted").Original != original.Position {
		t.Fatal(last(m))
	}
	e.ID, e.At = "different", workAt(at+5)
	q := *e.Sale
	q.Quantity = 1
	e.Sale = &q
	submit(t, m, e, "conflict")
	foreign.Profile = "A"
	foreign.Version = 3
	submit(t, m, sellAt("undo", at+6, m.version, foreign), "accepted")
	submit(t, m, sellAt("mine", at+7, m.version, home), "accepted")
	submit(t, m, eatBread("eat-home", "A", at+8, m.version), "accepted")
	if !strings.Contains(trialSummary(m.journal), "Всего продано порций 2, фактическая выручка 6.") {
		t.Fatal(trialSummary(m.journal))
	}
	if m.world.inventory.Profiles["C"].Bread != 1 || m.world.inventory.Bakeries[0].Bread != 1 || len(m.world.inventory.Shelf) != 0 {
		t.Fatal(last(m))
	}
	auditBusiness(t, m.journal, m.receipts)
}
func TestSalesAC04(t *testing.T) {
	r := hireInput(t)
	if r.Inventory.Profiles["B"].Wallet != 9 || r.Inventory.Profiles["A"].Bread+r.Inventory.Bakeries[0].Bread != 7 {
		t.Fatal(r.Summary)
	}
	auditBusiness(t, r.Journal, r.Receipts)
	r = bakeryRun(t, "m3")
	if r.Inventory.Fund != 18 || r.Inventory.Bakeries[0].Cash != 5 || r.Inventory.Profiles["B"].Wallet != 1 {
		t.Fatal(r.Summary)
	}
}
