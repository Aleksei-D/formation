package model

import (
	"fmt"
	"os"
	"reflect"
	"testing"
	"time"
)

func closeAt(m *timeline, id string, at time.Duration, destination string) event {
	b := m.world.inventory.Bakeries[0]
	v := m.version
	return event{ID: id, At: workAt(at), Operation: Operation{Intent: id, Expected: &v, Close: &closeRequest{b.Owner, b.ID, &b.Cash, &b.WagesOnly, &b.Grain, &b.Bread, destination}}}
}
func TestRightsAC01And02(t *testing.T) {
	data, err := os.ReadFile("testdata/rights-m21.json")
	if err != nil {
		t.Fatal(err)
	}
	r := runDocument(t, data)
	for _, a := range r.Actions {
		if a.Error != "" {
			t.Fatal(a)
		}
	}
	if r.State != 1345 || len(r.Journal) != 1346 || !reflect.DeepEqual(r, runDocument(t, []byte(encode(t, r.Input)))) {
		t.Fatal(r.Summary)
	}
	for i, row := range r.Journal {
		p := row.Inventory.Profiles["A"]
		if row.ID == "second" {
			if row.Status != "rejected" {
				t.Fatal(row)
			}
		} else if row.Status != "accepted" {
			t.Fatal(row)
		}
		if row.After == 1300 && (p.Wallet != 8 || p.Experience != 14 || p.Buyout != 38 || p.roomPrice() != 1 || p.Bread != 56) {
			t.Fatal(i, p)
		}
		if row.After >= 1301 && row.After < 1341 && (p.Trial.Active == nil || p.roomPrice() != 1 || p.Wallet != 6) {
			t.Fatal(i, p)
		}
		if row.After == 1341 && (p.Trial.Free != 4 || p.Buyout != 39 || p.Experience != 15 || p.Business != "" || p.roomPrice() != 0) {
			t.Fatal(row)
		}
		if row.After >= 1343 && (len(row.Inventory.Bakeries) != 1 || p.Business != "owned/room" || !p.PreparationUsed || p.Trial.Lots["private"] != (lot{1, 4, 2}) || row.Inventory.Fund != 0) {
			t.Fatal(row)
		}
	}
	auditBusiness(t, r.Journal, r.Receipts)
	m, at := continueRun(t, r.Input)
	if m.world.inventory.Bakeries[0].Cash != 5 || m.world.inventory.Bakeries[0].Grain != 1 {
		t.Fatal(r.Summary)
	}
	refuse(t, m, hireEvent("job", at, m.version, post(m, at+time.Hour, 5)), "личная")
	e := roomAt("again", at+1, 1342, quote("room", 0, 0, 6))
	e.Intent = "room"
	if submit(t, m, e, "accepted").Original != 1343 {
		t.Fatal(last(m))
	}
	e.ID, e.At, e.Business = "other", workAt(at+2), &businessRequest{Profile: "A", Open: quote("room", 39, 0, 0)}
	submit(t, m, e, "conflict")
	submit(t, m, trialEvent("unlist", at+3, m.version, trialOps{Unlist: &lotRef{"A", "private", 1}}), "accepted")
	submit(t, m, trialEvent("put", at+4, m.version, trialOps{Home: &portion{"A", "oven14", 4}}), "accepted")
	submit(t, m, hireEvent("real", at+5, m.version, post(m, at+time.Hour, 5)), "accepted")
	refuse(t, m, closeAt(m, "pending", at+6, "home"), "места")
	advanceTo(m, t, workAt(at+time.Hour))
	at += time.Hour + 1
	submit(t, m, closeAt(m, "closed", at, "home"), "accepted")
	if p := m.world.inventory.Profiles["A"]; p.roomPrice() != 39 || p.Wallet != 5 || p.Bread != 60 || p.Buyout != 39 {
		t.Fatal(p)
	}
	for i := 0; i < 34; i++ {
		if i%6 == 0 {
			at += 25 * time.Hour
			advanceTo(m, t, workAt(at-1))
		}
		submit(t, m, startOrder(fmt.Sprint("new-order", i), "A", at, m.version), "accepted")
		at += time.Minute + 1
		advanceTo(m, t, workAt(at-1))
	}
	submit(t, m, roomAt("reopened", at, m.version, quote("room", 39, 0, 0)), "accepted")
	if m.world.inventory.Fund != 19 || m.world.inventory.Profiles["A"].Wallet != 0 {
		t.Fatal(last(m))
	}
	auditBusiness(t, m.journal, m.receipts)
}
func TestRightsAC03And04(t *testing.T) {
	m, at := capital(t, 39, 39)
	submit(t, m, roomAt("free", at, m.version, quote("room", 0, 0, 39)), "accepted")
	e := closeAt(m, "close", at+1, "home")
	submit(t, m, e, "accepted")
	refuse(t, m, roomAt("discount", at+2, m.version, quote("room", 0, 0, 39)), "условия")
	refuse(t, m, prepare("more", "A", at+3, m.version, 10, 0, 0), "недоступна")
	submit(t, m, roomAt("paid", at+4, m.version, quote("room", 39, 0, 0)), "accepted")
	e.At, e.ID = workAt(at+5), "repeat"
	if submit(t, m, e, "accepted").Original == 0 || m.world.inventory.Fund != 19 || m.world.inventory.Bakeries[0].ID != "owned/paid" {
		t.Fatal(last(m))
	}
	auditBusiness(t, m.journal, m.receipts)
	m = earn(t, 0, "A")
	e = closeAt(m, "confirm", 1, "home")
	e.Close.Remove = amount(14)
	refuse(t, m, e, "остатки")
	submit(t, m, arrival("other", workAt(2), "B", m.version), "accepted")
	e = closeAt(m, "foreign", 3, "home")
	e.Close.Profile = "B"
	refuse(t, m, e, "права")
	submit(t, m, closeAt(m, "ok", 4, "home"), "accepted")
	if m.world.inventory.Sources.Withdrawals != 15 || m.world.inventory.Profiles["A"].roomPrice() != 39 {
		t.Fatal(last(m))
	}
	auditBusiness(t, m.journal, m.receipts)
	for _, destination := range []string{"home", "discard"} {
		m, at = continueRun(t, salesInput(t).Input)
		refuse(t, m, closeAt(m, "listed", at, destination), "лоты")
		submit(t, m, sellAt("back", at+1, m.version, saleRequest{Profile: "A", Bakery: "owned/shop", Action: "unlist", Lot: "shelf", Version: 4}), "accepted")
		c := submit(t, m, closeAt(m, "end", at+2, destination), "accepted").Changes.Close
		if c.Bread+c.Delivered != 5 || len(m.world.inventory.Bakeries) != 0 {
			t.Fatal(c)
		}
		if destination == "home" {
			submit(t, m, eatBread("eat", "A", at+3, m.version), "accepted")
		} else if c.Bread != 5 {
			t.Fatal(c)
		}
		auditBusiness(t, m.journal, m.receipts)
	}
	m, at = continueRun(t, bakeryRun(t, "m3").Input)
	c := submit(t, m, closeAt(m, "refund", at, "home"), "accepted").Changes.Close
	if c.Refund != 5 || c.Grain != 1 || m.world.inventory.Profiles["A"].Wallet != 5 {
		t.Fatal(c)
	}
	for i := 0; i < 2; i++ {
		refuse(t, m, roomAt(fmt.Sprint("short", i), at+time.Duration(i+1), m.version, quote("room", 39, 0, 0)), "личных")
	}
	auditBusiness(t, m.journal, m.receipts)
}
