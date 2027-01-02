package model

import (
	"fmt"
	"os"
	"reflect"
	"testing"
	"time"
)

func hireEvent(id string, at time.Duration, v uint64, h hiring) event {
	return event{ID: id, At: workAt(at), Operation: Operation{Intent: id, Expected: &v, Hire: &h}}
}
func post(m *timeline, until time.Duration, w int) hiring {
	return hiring{Profile: "A", Action: "post", Bakery: m.world.inventory.Profiles["A"].Business, Wage: w, Until: workAt(until)}
}
func acceptPlace(h hiring, id, who string) hiring {
	h.Action, h.Place, h.Profile = "take", id, who
	return h
}
func hireInput(t *testing.T) scenarioResult {
	data, err := os.ReadFile("testdata/hire-m1.json")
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
func TestHireAC01To04(t *testing.T) {
	r := hireInput(t)
	prefix := bakeryRun(t, "m1")
	if !reflect.DeepEqual(prefix.Journal, r.Journal[:916]) || !reflect.DeepEqual(prefix.Input.Actions, r.Input.Actions[:len(prefix.Input.Actions)]) {
		t.Fatal("prefix")
	}
	for i := 916; i < 958; i++ {
		row := r.Journal[i]
		inv := row.Inventory
		b := inv.Bakeries[0]
		worker := inv.Profiles["B"]
		if row.Status != "accepted" || row.After != uint64(i-3) || inv.Profiles["A"].Bread != 3 || b.Cash != 0 || b.Grain != 0 || worker.WarehouseRemaining != prefix.Inventory.Profiles["B"].WarehouseRemaining {
			t.Fatal(row)
		}
		if i < 957 {
			s := inv.Shifts["place"]
			if s.Cash != 5 || s.Targeted != 0 || inv.ShiftObligations != 5 || b.Bread != 0 || worker.Wallet != 4 || (s.Worker == "B") != (i > 916) || s.Progress != max(0, i-917) {
				t.Fatal(row)
			}
		} else if worker.Experience != 1 || worker.Wallet != 9 || b.Bread != 4 || inv.ShiftObligations != 0 || len(inv.Shifts) != 0 || worker.Shift != "" || row.At != "2027-01-03T01:21:20.000000004Z" {
			t.Fatal(row)
		}
	}
	if r.State != 954 || !reflect.DeepEqual(r, runDocument(t, []byte(encode(t, r.Input)))) {
		t.Fatal(r.Summary)
	}
	auditBusiness(t, r.Journal, r.Receipts)
	input := prefix.Input
	for _, n := range []int{2, 3} {
		cut := input
		cut.Actions = append(input.Actions[:len(input.Actions)-n:len(input.Actions)-n], input.Actions[len(input.Actions)-1])
		m, at := continueRun(t, cut)
		refuse(t, m, hireEvent("post", at, m.version, post(m, at+time.Hour, 5)), "личная")
	}
	m, at := continueRun(t, input)
	h := post(m, at+time.Hour, 6)
	refuse(t, m, hireEvent("short", at, m.version, h), "обеспечения")
	h.Wage = 5
	h.Profile = "B"
	refuse(t, m, hireEvent("other", at+1, m.version, h), "владелец")
	h.Profile = "A"
	submit(t, m, hireEvent("good", at+2, m.version, h), "accepted")
	refuse(t, m, hireEvent("empty", at+3, m.version, h), "обеспечения")
	refuse(t, m, businessAt("locked", at+4, m.version, businessRequest{Profile: "A", Bakery: h.Bakery, Withdraw: amount(1)}), "кассы")
}

func hireClock(t *testing.T) *timeline {
	m := earn(t, 0, "A")
	submit(t, m, arrival("B", workAt(1), "B", 2), "accepted")
	submit(t, m, arrival("C", workAt(2), "C", 3), "accepted")
	return m
}
func TestHireAC02And03(t *testing.T) {
	m := hireClock(t)
	h := post(m, time.Minute, 5)
	submit(t, m, hireEvent("ad", 3, m.version, h), "accepted")
	refuse(t, m, hireEvent("self", 4, m.version, acceptPlace(h, "ad", "A")), "свободный")
	bad := acceptPlace(h, "ad", "B")
	bad.Wage = 4
	refuse(t, m, hireEvent("bad", 5, m.version, bad), "изменилась")
	submit(t, m, startOrder("busy", "B", 6, m.version), "accepted")
	refuse(t, m, hireEvent("occupied", 7, m.version, acceptPlace(h, "ad", "B")), "свободный")
	advanceTo(m, t, workAt(time.Minute-1))
	submit(t, m, hireEvent("late", time.Minute, m.version+1, acceptPlace(h, "ad", "C")), "rejected")
	inv := m.world.inventory
	if inv.ShiftObligations != 0 || inv.Bakeries[0].WagesOnly != 15 || inv.Bakeries[0].Grain != 3 || len(inv.Shifts) != 0 {
		t.Fatal(last(m))
	}
	auditBusiness(t, m.journal, m.receipts)
	m = earn(t, 6, "A")
	at := 6*time.Minute + 1
	h = post(m, at+time.Minute, 18)
	submit(t, m, businessAt("in", at, m.version, businessRequest{Profile: "A", Bakery: h.Bakery, Deposit: amount(6)}), "accepted")
	s := submit(t, m, hireEvent("ad", at+1, m.version, h), "accepted").Changes.Shift.Place
	if s.Cash != 3 || s.Targeted != 15 {
		t.Fatal(s)
	}
	advanceTo(m, t, h.Until)
	if b := m.world.inventory.Bakeries[0]; b.Cash != 6 || b.WagesOnly != 15 || b.Grain != 3 {
		t.Fatal(b)
	}
	auditBusiness(t, m.journal, m.receipts)
}
func TestHireAC04Race(t *testing.T) {
	for _, first := range []string{"B", "C"} {
		m := hireClock(t)
		h := post(m, time.Second, 5)
		ad := hireEvent("ad", 3, m.version, h)
		submit(t, m, ad, "accepted")
		submit(t, m, hireEvent("second", 4, m.version, h), "accepted")
		refuse(t, m, hireEvent("full", 5, m.version, h), "обеспечения")
		b := hireEvent("b", 6, m.version, acceptPlace(h, "ad", "B"))
		c := hireEvent("c", 6, m.version, acceptPlace(h, "ad", "C"))
		if first == "C" {
			b, c = c, b
		}
		deliver(m, t, b, c)
		advanceTo(m, t, b.At)
		if last(m).Status != "rejected" || m.world.inventory.Shifts["ad"].Worker != first {
			t.Fatal(last(m))
		}
		refuse(t, m, hireEvent("fresh", 7, m.version, *c.Hire), "изменилась")
		refuse(t, m, startOrder("busy", first, 8, m.version), "занят")
		refuse(t, m, hireEvent("two", 9, m.version, acceptPlace(h, "second", first)), "свободный")
		if first == "B" {
			for i := 1; i <= 40; i++ {
				submit(t, m, tap(fmt.Sprint("hit", i), first, "ad", i, time.Duration(10+i), m.version), "accepted")
			}
		} else {
			leave := arrival("exit", workAt(10), first, m.version)
			leave.Leave, leave.Join = leave.Join, nil
			submit(t, m, leave, "accepted")
		}
		advanceTo(m, t, workAt(5*time.Minute))
		for i, e := range []event{ad, b, c} {
			e.ID = "retry" + e.ID
			e.At = workAt(5*time.Minute + time.Duration(i+1))
			row := submit(t, m, e, []string{"accepted", "accepted", "rejected"}[i])
			if row.Original == 0 || row.After != row.Before {
				t.Fatal(row)
			}
		}
		inv := m.world.inventory
		if inv.Profiles[first].Wallet != 5 || inv.Profiles[first].Experience != 1 || inv.ShiftObligations != 0 || inv.Bakeries[0].WagesOnly != 10 || inv.Bakeries[0].Bread != 4 || inv.Bakeries[0].Grain != 2 || len(m.pending) != 0 {
			t.Fatal(last(m))
		}
		auditBusiness(t, m.journal, m.receipts)
	}
}
