package model

import (
	"fmt"
	"os"
	"reflect"
	"testing"
	"time"
)

func bookingRun(t *testing.T, sec int) scenarioResult {
	raw, err := os.ReadFile(fmt.Sprintf("testdata/booking-%d.json", sec))
	if err != nil {
		t.Fatal(err)
	}
	r := runDocument(t, raw)
	for _, a := range r.Actions {
		if a.Error != "" {
			t.Fatal(a)
		}
	}
	for _, row := range r.Journal {
		if (row.Status == "rejected") != (row.ID == "later" || sec == 60 && row.ID == "take") {
			t.Fatal(row)
		}
	}
	auditBusiness(t, r.Journal, r.Receipts)
	if !reflect.DeepEqual(r, runDocument(t, []byte(encode(t, r.Input)))) {
		t.Fatal("replay")
	}
	return r
}
func bookAt(m *timeline, id string, at time.Duration, q bookingRequest) event {
	v := m.version
	return event{ID: id, At: workAt(at), Operation: Operation{Intent: id, Expected: &v, Booking: &q}}
}
func TestBookingAC01And02(t *testing.T) {
	for _, sec := range []int{59, 60} {
		r := bookingRun(t, sec)
		for i := 1074; i < 1079; i++ {
			inv := r.Journal[i].Inventory
			if inv.Bookings != (i-1074)*2 || inv.ShiftObligations != 5 || inv.Bakeries[0].Cash != 5 || inv.Bakeries[0].Grain != 1 || len(inv.Shifts) != 1 || inv.Shifts["auto"].Hidden != (i < 1078) || len(inv.board("B")) != 1+(i-1074)/4 {
				t.Fatal(i)
			}
		}
		inv := r.Inventory
		if inv.Bookings+inv.ShiftObligations != 0 || len(inv.Collections)+len(inv.Shifts) != 0 || inv.Profiles["E"].Wallet != 8 {
			t.Fatal(inv)
		}
		if sec == 59 {
			if r.State != 1120 || inv.Profiles["B"].Wallet != 5 || inv.Profiles["D"].Bread != 4 || inv.Bakeries[0].Cash != 13 || r.Journal[len(r.Journal)-1].At != "2027-01-08T01:41:59Z" {
				t.Fatal(r.Summary)
			}
			m, at := continueRun(t, r.Input)
			submit(t, m, eatBread("eat", "D", at, m.version), "accepted")
			auditBusiness(t, m.journal, m.receipts)
		} else if r.State != 1080 || inv.Profiles["B"].Wallet != 0 || inv.Profiles["D"].Wallet != 8 || inv.Bakeries[0].Cash != 10 || inv.Bakeries[0].Grain != 2 {
			t.Fatal(r.Summary)
		}
	}
}
func startBooking(t *testing.T, mode string) (*timeline, time.Duration, bookingRequest) {
	m, at := saleCut(t, bookingRun(t, 59).Input, "auto")
	m.exchange = true
	q := bookingRequest{Bakery: "owned/shop", Profile: "A", Price: 2, Due: workAt(at + 300*time.Second), Action: mode}
	if mode == "auto" {
		q.Wage = 5
	}
	submit(t, m, bookAt(m, "collect", at, q), "accepted")
	q.Wage = 0
	q.Collection = "collect"
	q.Profile = "D"
	q.Action = "book"
	q.Quantity = 3
	q.Total = 6
	return m, at, q
}
func TestBookingAC03Manual(t *testing.T) {
	for _, delay := range []int{60, 61} {
		m, at, q := startBooking(t, "manual")
		submit(t, m, bookAt(m, "three", at+1, q), "accepted")
		lock := bookingRequest{Action: "hire", Profile: "A", Collection: "collect", Bakery: q.Bakery, Wage: 5, Quantity: 3}
		submit(t, m, bookAt(m, "lock", at+2, lock), "accepted")
		withdraw := bookingRequest{Action: "withdraw", Profile: "D", Collection: "collect", Bakery: q.Bakery, Order: "three"}
		refuse(t, m, bookAt(m, "late", at+3, withdraw), "закреплён")
		h := acceptPlace(post(m, at+300*time.Second, 5), "collect", "B")
		submit(t, m, hireEvent("accept", at+time.Duration(delay)*time.Second, m.version, h), "accepted")
		advanceTo(m, t, q.Due)
		if delay == 61 {
			if m.world.inventory.Profiles["D"].Wallet != 8 || m.world.inventory.ShiftObligations != 5 || m.world.inventory.Bookings != 0 {
				t.Fatal(last(m))
			}
			advanceTo(m, t, workAt(at+301*time.Second))
		}
		inv := m.world.inventory
		b := inv.Bakeries[0]
		if inv.Profiles["B"].Wallet != 5 || inv.Bookings+inv.ShiftObligations != 0 {
			t.Fatal(inv)
		}
		if delay == 60 && (b.Cash != 11 || b.Bread != 1 || inv.Profiles["D"].Bread != 3) || delay == 61 && (b.Cash != 5 || b.Bread != 4 || inv.Profiles["D"].Bread != 0) {
			t.Fatal(b)
		}
		auditBusiness(t, m.journal, m.receipts)
	}
}
func TestBookingAC04(t *testing.T) {
	m, at, q := startBooking(t, "auto")
	wrong := q
	wrong.Profile = "A"
	refuse(t, m, bookAt(m, "self", at+1, wrong), "права")
	wrong = q
	wrong.Total = 5
	refuse(t, m, bookAt(m, "cost", at+2, wrong), "сумму")
	e := bookAt(m, "three", at+3, q)
	pos := submit(t, m, e, "accepted").Position
	refuse(t, m, hireEvent("early", at+4, m.version, acceptPlace(post(m, at+60*time.Second, 5), "collect", "B")), "изменилась")
	submit(t, m, bookAt(m, "back", at+5, bookingRequest{Action: "withdraw", Profile: "D", Collection: "collect", Bakery: q.Bakery, Order: "three"}), "accepted")
	if m.world.inventory.Bookings != 0 || m.world.inventory.Profiles["D"].Wallet != 8 {
		t.Fatal(last(m))
	}
	submit(t, m, bookAt(m, "again", at+6, q), "accepted")
	advanceTo(m, t, workAt(at+60*time.Second))
	e.At, e.ID = workAt(at+61*time.Second), "retry"
	if submit(t, m, e, "accepted").Original != pos || m.world.inventory.Profiles["D"].Wallet != 8 || m.world.inventory.Bookings+m.world.inventory.ShiftObligations != 0 {
		t.Fatal(last(m))
	}
	auditBusiness(t, m.journal, m.receipts)

	m = earn(t, 2, "A")
	at = 2*time.Minute + 1
	submit(t, m, arrival("worker", workAt(at), "B", m.version), "accepted")
	submit(t, m, hireEvent("paid-ad", at+1, m.version, post(m, at+time.Hour, 12)), "accepted")
	submit(t, m, hireEvent("paid-job", at+2, m.version, acceptPlace(post(m, at+time.Hour, 12), "paid-ad", "B")), "accepted")
	at += 5 * time.Minute
	advanceTo(m, t, workAt(at-1))
	id := m.world.inventory.Profiles["A"].Business
	submit(t, m, businessAt("fund", at, m.version, businessRequest{Profile: "A", Bakery: id, Deposit: amount(2)}), "accepted")
	auto := bookingRequest{Profile: "A", Bakery: id, Action: "auto", Due: workAt(at + time.Hour), Price: 2, Wage: 5}
	x := submit(t, m, bookAt(m, "mixed", at+1, auto), "accepted")
	if x.Changes.Shift.Place.Cash != 2 || x.Changes.Shift.Place.Targeted != 3 {
		t.Fatal(x)
	}
	submit(t, m, bookAt(m, "cancel", at+2, bookingRequest{Profile: "A", Bakery: id, Action: "cancel", Collection: "mixed"}), "accepted")
	if b := m.world.inventory.Bakeries[0]; b.Cash != 2 || b.WagesOnly != 3 || b.Grain != 2 {
		t.Fatal(b)
	}
	auditBusiness(t, m.journal, m.receipts)
}
