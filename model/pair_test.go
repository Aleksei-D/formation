package model

import (
	"os"
	"reflect"
	"testing"
	"time"
)

func pairRun(t *testing.T, name string) scenarioResult {
	raw, err := os.ReadFile("testdata/pair-" + name + ".json")
	if err != nil {
		t.Fatal(err)
	}
	r := runDocument(t, raw)
	for _, a := range r.Actions {
		if a.Error != "" {
			t.Fatal(a)
		}
	}
	for _, x := range r.Journal {
		if x.Status != "accepted" {
			t.Fatal(x)
		}
	}
	if !reflect.DeepEqual(r, runDocument(t, []byte(encode(t, r.Input)))) {
		t.Fatal("replay")
	}
	auditBusiness(t, r.Journal, r.Receipts)
	return r
}
func TestPairAC01And02(t *testing.T) {
	r := pairRun(t, "sale")
	start := r.Journal[1073].Inventory
	if start.Bakeries[0].Cash != 10 || start.Bakeries[0].Grain != 2 || start.Profiles["D"].Wallet != 8 || start.Profiles["E"].Wallet != 8 || start.Sources.Withdrawals != 2 || start.Sources.WarehouseCoins != 28 {
		t.Fatal(start)
	}
	x := r.Journal[1074]
	inv := x.Inventory
	n, g, b := inv.held("owned/shop")
	if x.ID != "pair" || n != 2 || g != 2 || b != 8 || inv.ShiftObligations != 10 || inv.Bakeries[0].Cash != 0 || x.Changes.Shift.Second.Cash != 5 {
		t.Fatal(x)
	}
	for _, id := range []string{"B", "C"} {
		if r.Inventory.Profiles[id].Wallet != 5 || r.Inventory.Profiles[id].Experience != 1 {
			t.Fatal(id)
		}
	}
	inv = r.Journal[1157].Inventory
	if !inv.Profiles["A"].Away || inv.ShiftObligations != 0 || inv.Bakeries[0].Cash != 0 || inv.Bakeries[0].Bread != 8 || inv.Shelf[internalPrefix+"batch/pair"].lot != (lot{2, 8, 2}) {
		t.Fatal(inv)
	}
	inv = r.Inventory
	if inv.Bakeries[0].Cash != 16 || inv.Bakeries[0].Bread != 0 || len(inv.Shelf) != 0 || inv.Profiles["D"].Bread != 4 || inv.Profiles["E"].Bread != 4 || inv.Profiles["E"].Wallet+inv.Profiles["D"].Wallet != 0 {
		t.Fatal(r.Summary)
	}
}
func TestPairAC03(t *testing.T) {
	r := pairRun(t, "expire")
	x := r.Journal[1117]
	if x.Changes.Shift.Action != "expired" || x.At != r.Journal[1074].Changes.Shift.Place.Until || !x.Inventory.Profiles["A"].Away {
		t.Fatal(x)
	}
	inv := r.Inventory
	b := inv.Bakeries[0]
	if r.State != 1119 || inv.Profiles["A"].Away || b.Cash != 5 || b.Grain != 1 || b.Bread != 4 || inv.listed(b.ID) != 4 || inv.Profiles["B"].Wallet != 5 || inv.Profiles["C"].Wallet != 0 || inv.Profiles["D"].Wallet+inv.Profiles["E"].Wallet != 16 || len(inv.Shifts) != 0 || inv.ShiftObligations != 0 {
		t.Fatal(r.Summary)
	}
}
func TestPairAC04(t *testing.T) {
	r := pairRun(t, "sale")
	m, at := saleCut(t, r.Input, "pair")
	m.exchange = true
	h := post(m, at+8*time.Hour, 6)
	h.Pair = true
	h.Price = amount(2)
	refuse(t, m, hireEvent("poor", at, m.version, h), "обеспечения")
	h.Profile = "D"
	refuse(t, m, hireEvent("foreign", at+1, m.version, h), "владелец")
	h.Profile = "A"
	h.Wage = 5
	e := hireEvent("both", at+2, m.version, h)
	x := submit(t, m, e, "accepted")
	refuse(t, m, businessAt("takeout", at+3, m.version, businessRequest{Profile: "A", Bakery: h.Bakery, Withdraw: amount(1)}), "кассы")
	e.ID = "retry"
	e.At = workAt(at + 4)
	if submit(t, m, e, "accepted").Original != x.Position {
		t.Fatal(last(m))
	}
	advanceTo(m, t, h.Until)
	if m.world.inventory.Bakeries[0].Cash != 10 || m.world.inventory.Bakeries[0].Grain != 2 || len(m.world.inventory.Shifts) != 0 {
		t.Fatal(last(m))
	}
	auditBusiness(t, m.journal, m.receipts)

	m = earn(t, 6, "A")
	at = 6*time.Minute + 1
	h = post(m, at+time.Hour, 9)
	h.Pair = true
	submit(t, m, businessAt("deposit", at, m.version, businessRequest{Profile: "A", Bakery: h.Bakery, Deposit: amount(3)}), "accepted")
	x = submit(t, m, hireEvent("mixed", at+1, m.version, h), "accepted")
	if x.Changes.Shift.Place.Targeted != 9 || x.Changes.Shift.Second.Targeted != 6 || x.Changes.Shift.Second.Cash != 3 {
		t.Fatal(x)
	}
	advanceTo(m, t, h.Until)
	if b := m.world.inventory.Bakeries[0]; b.Cash != 3 || b.WagesOnly != 15 || b.Grain != 3 {
		t.Fatal(b)
	}
	auditBusiness(t, m.journal, m.receipts)
}
