package model

import (
	"os"
	"reflect"
	"testing"
	"time"
)

func exchangeRun(t *testing.T, name string) scenarioResult {
	data, err := os.ReadFile("testdata/exchange-" + name + ".json")
	if err != nil {
		t.Fatal(err)
	}
	r := runDocument(t, data)
	for _, a := range r.Actions {
		if a.Error != "" {
			t.Fatal(a)
		}
	}
	if !reflect.DeepEqual(r, runDocument(t, []byte(encode(t, r.Input)))) {
		t.Fatal("replay")
	}
	auditBusiness(t, r.Journal, r.Receipts)
	return r
}
func pick(id string, at time.Duration, v uint64, who string, o offer, fast, portions int) event {
	return event{ID: id, At: workAt(at), Operation: Operation{Intent: id, Expected: &v, Choose: &choice{Profile: who, Offer: o, Fast: &fast, Portions: &portions}}}
}
func TestExchangeAC01And02(t *testing.T) {
	r := exchangeRun(t, "m15")
	list := r.Board["B"]
	if len(list) != 3 || list[0].Place != "short" || list[0].Wage != 5 || list[1].Place != "long" || list[1].Wage != 9 || list[2].Base != 10 || len(r.Board["A"]) != 1 {
		t.Fatal(list)
	}
	m, at := continueRun(t, r.Input)
	m.exchange = true
	B := pick("late", at+1, m.version, "B", list[0], 1, 1)
	submit(t, m, pick("first", at, m.version, "C", list[0], 0, 0), "accepted")
	if m.world.inventory.board("C") != nil {
		t.Fatal("busy")
	}
	refuse(t, m, B, "версия")
	refuse(t, m, pick("still", at+2, m.version, "B", list[0], 1, 1), "обновите")
	wrong := list[1]
	wrong.Base = 40
	refuse(t, m, pick("wrong", at+3, m.version, "B", wrong, 1, 1), "обновите")
	before := m.world.inventory.Profiles["B"]
	if before.WarehouseRemaining != 6 || before.Bread != 1 || before.Food != nil {
		t.Fatal(before)
	}
	submit(t, m, pick("confirm", at+4, m.version, "B", list[2], 1, 1), "accepted")
	if m.world.inventory.Profiles["B"].WarehouseRemaining != 5 {
		t.Fatal(last(m))
	}
	advanceTo(m, t, workAt(at+5*time.Minute))
	auditBusiness(t, m.journal, m.receipts)
	m = hireClock(t)
	m.exchange = true
	for i, key := range []string{"z", "a"} {
		submit(t, m, hireEvent(key, time.Duration(i+3), m.version, post(m, time.Hour, 4)), "accepted")
	}
	list = m.world.inventory.board("C")
	if len(list) != 3 || list[0].Place != "z" || list[1].Place != "a" || list[2].Place != "" {
		t.Fatal(list)
	}
	m = earn(t, 6)
	if len(m.world.inventory.board("A")) != 0 {
		t.Fatal("quota")
	}
}
func TestExchangeAC03(t *testing.T) {
	r := exchangeRun(t, "m16")
	x := r.Journal[52]
	p := x.Inventory.Profiles["B"]
	if x.ID != "exit" || !p.Away || p.Warehouse.Active.Progress != 4 || p.Satiety != 1 || p.Wallet != 3 || p.Bread != 0 {
		t.Fatal(x)
	}
	paid := r.Journal[55]
	p = r.Inventory.Profiles["B"]
	if r.State != 57 || paid.At != "2027-01-02T00:04:12Z" || paid.Changes.Work.Paid != 1 || !paid.Inventory.Profiles["B"].Away || p.Away || p.Wallet != 4 || p.WarehouseRemaining != 5 || p.Satiety != 1 || p.Warehouse.Active != nil || p.Food.Spent != 1 || r.Inventory.Sources.WarehouseCoins != 1 {
		t.Fatal(r.Summary)
	}
}
func TestExchangeAC04(t *testing.T) {
	r := exchangeRun(t, "m15")
	for _, fast := range []int{0, 2} {
		m, at := continueRun(t, r.Input)
		m.exchange = true
		e := pick("longer", at, m.version, "B", r.Board["B"][1], fast, fast/2)
		row := submit(t, m, e, "accepted")
		until := at + time.Duration(480-50*fast)*time.Second
		advanceTo(m, t, workAt(until-1))
		if last(m).Changes.Shift.Place.Progress != 79 || m.world.inventory.Profiles["B"].Wallet != 3 {
			t.Fatal(last(m))
		}
		advanceTo(m, t, workAt(until))
		v := m.world.inventory
		if v.Bakeries[0].Bread != 8 || v.Bakeries[0].Grain != 0 || v.ShiftObligations != 5 || v.Profiles["B"].Wallet != 12 || v.Profiles["B"].Experience != 2 {
			t.Fatal(last(m))
		}
		e.ID, e.At = "repeat", workAt(until+1)
		if submit(t, m, e, "accepted").Original != row.Position {
			t.Fatal(last(m))
		}
		auditBusiness(t, m.journal, m.receipts)
	}
}

func TestExchangeAC04Mixed(t *testing.T) {
	r := exchangeRun(t, "m15")
	m, at := continueRun(t, r.Input)
	m.exchange = true
	submit(t, m, pick("mix", at, m.version, "B", r.Board["B"][1], 2, 1), "accepted")
	advanceTo(m, t, workAt(at+18*time.Second))
	e := tap("edge", "B", "long", 1, at+19*time.Second, m.version)
	row := submit(t, m, e, "accepted")
	if s := row.Changes.Shift.Place; s.Progress != 20 || s.Next != workAt(at+25*time.Second) {
		t.Fatal(s)
	}
	advanceTo(m, t, workAt(at+25*time.Second-1))
	if last(m).ID != "edge" {
		t.Fatal(last(m))
	}
	advanceTo(m, t, workAt(at+25*time.Second))
	if last(m).Changes.Shift.Place.Progress != 21 {
		t.Fatal(last(m))
	}
	end := at + 379*time.Second
	advanceTo(m, t, workAt(end-1))
	if m.world.inventory.Profiles["B"].Wallet != 3 {
		t.Fatal(last(m))
	}
	advanceTo(m, t, workAt(end))
	if last(m).Changes.Shift.Action != "paid" || m.world.inventory.Profiles["B"].Wallet != 12 {
		t.Fatal(last(m))
	}
	e.ID, e.At = "again", workAt(end+1)
	if submit(t, m, e, "accepted").Original != row.Position {
		t.Fatal(last(m))
	}
	auditBusiness(t, m.journal, m.receipts)
}
