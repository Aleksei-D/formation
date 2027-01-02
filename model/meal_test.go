package model

import (
	"fmt"
	"os"
	"reflect"
	"testing"
	"time"
)

func paid(t *testing.T, m *timeline, id string, at time.Duration, who string, o offer, fast, n int, choice string) event {
	t.Helper()
	e := pick(id, at, m.version, who, o, fast, n)
	e.Choose.Lunch = choice
	submit(t, m, e, "accepted")
	return e
}
func storage() offer { return offer{Base: 10, Wage: 1, Payer: "warehouse", Recipient: "warehouse"} }
func TestVariantsLong(t *testing.T) {
	m, at := saleCut(t, pairRun(t, "sale").Input, "pair")
	h := post(m, at+time.Hour, 10)
	h.Long = true
	for k := 0; k < 2; k++ {
		submit(t, m, startOrder(fmt.Sprint("extra", k), "B", at, m.version), "accepted")
		at += time.Minute + 1
		advanceTo(m, t, workAt(at-1))
	}
	id := "B"
	submit(t, m, trialEvent("batch", at, m.version, trialOps{Rent: &id}), "accepted")
	at += 4*time.Minute + 1
	advanceTo(m, t, workAt(at-1))
	submit(t, m, trialEvent("carry", at, m.version, trialOps{Home: &portion{"B", "batch", 4}}), "accepted")
	submit(t, m, hireEvent("shift", at+1, m.version, h), "accepted")
	paid(t, m, "long", at+2, "B", m.world.inventory.board("B")[0], 2, 1, "")
	at += 380*time.Second + 2
	advanceTo(m, t, workAt(at-1))
	if m.world.inventory.Bakeries[0].Bread != 0 {
		t.Fatal(last(m))
	}
	advanceTo(m, t, workAt(at))
	inv := m.world.inventory
	if p := inv.Profiles["B"]; p.Wallet != 10 || p.Experience != 2 || inv.Bakeries[0].Bread != 8 || p.Food.Eaten != 1 || p.Food.Spent != 2 {
		t.Fatal(p)
	}
	submit(t, m, sellAt("lot8", at+1, m.version, saleRequest{Action: "list", Profile: "A", Bakery: h.Bakery, Quantity: 8, Price: 2}), "accepted")
	for j, who := range []string{"D", "E"} {
		q := buyRoll(4, 2, 0, uint64(j+1))
		q.Lot, q.Profile = "lot8", who
		submit(t, m, sellAt("sold"+who, at+time.Duration(2+j), m.version, q), "accepted")
	}
	if m.world.inventory.Bakeries[0].Cash != 16 {
		t.Fatal(last(m))
	}
	submit(t, m, businessAt("grain", at+4, m.version, businessRequest{Profile: "A", Bakery: h.Bakery, Purchase: &grainOrder{1, 1, 1}}), "accepted")
	refuse(t, m, hireEvent("shortage", at+5, m.version, h), "обеспечения")
	auditBusiness(t, m.journal, m.receipts)
}
func TestVariantsHint(t *testing.T) {
	for _, price := range []int{2, 1} {
		m := earn(t, 4, "A", "D")
		at := 4*time.Minute + 1
		submit(t, m, arrival("D", workAt(at), "D", m.version), "accepted")
		submit(t, m, arrival("B", workAt(at+1), "B", m.version), "accepted")
		for j := 0; j < 6; j++ {
			at += time.Second
			submit(t, m, startOrder(fmt.Sprint("cash", j), "B", at, m.version), "accepted")
			at += time.Minute
			advanceTo(m, t, workAt(at))
		}
		due := workAt(at + time.Hour)
		for j, who := range []string{"A", "D"} {
			at++
			submit(t, m, bookAt(m, "auto"+who, at, bookingRequest{Action: "auto", Bakery: m.world.inventory.Profiles[who].Business, Profile: who, Wage: 5, Price: []int{2, price}[j], Due: due}), "accepted")
		}
		for j, want := range []string{"", "autoA", ""} {
			if price == 1 {
				want = ""
			}
			inv := m.world.inventory
			before := encode(t, inv)
			if inv.hint("B") != want || encode(t, inv) != before || inv.ShiftObligations != 10 {
				t.Fatal(j, inv)
			}
			if j == 2 || price == 1 && j == 1 {
				break
			}
			who := []string{"A", "D"}[j]
			at++
			submit(t, m, bookAt(m, "reserve"+who, at, bookingRequest{Action: "book", Bakery: inv.Profiles[who].Business, Profile: "B", Collection: "auto" + who, Price: 2, Quantity: 1, Total: 2, Due: due}), "accepted")
		}
		auditBusiness(t, m.journal, m.receipts)
	}
}
func mealInput(t *testing.T) scenario {
	raw, err := os.ReadFile("testdata/meal-m16.json")
	if err != nil {
		t.Fatal(err)
	}
	return runDocument(t, raw).Input
}
func TestVariantsLunch(t *testing.T) {
	for _, mode := range []string{"plan", "speed", "plain"} {
		in := mealInput(t)
		if mode == "plain" {

			// Repeat from the same start, registering both orders on exact boundaries.

			n := len(in.Actions) - 4
			a, b := startOrder("third", "B", 360*time.Second, 0), startOrder("fourth", "B", 420*time.Second, 0)
			a.Expected = in.Actions[n].Register.Expected
			v := *a.Expected + 11
			b.Expected = &v
			end := workAt(480 * time.Second)
			in.Actions = append(in.Actions[:n], action{Register: &a}, action{Register: &b}, action{Advance: &end})
		} else if mode == "speed" {
			in.Actions[len(in.Actions)-2].Register.Choose.Lunch = ""
		}
		r := runDocument(t, []byte(encode(t, in)))
		p := r.Inventory.Profiles["B"]
		want, wallet, seconds := 0, 2, 140
		if mode == "plan" {
			want = 3
			if p.LastMeal != r.Clock || lastWork(r).Meal.First != "fast0" {
				t.Fatal(p)
			}
		}
		if mode == "plain" {
			seconds, wallet = 240, 4
		}
		if p.roomPrice()+6-p.Wallet != map[string]int{"plan": 40, "plain": 41, "speed": 43}[mode] {
			t.Fatal(p)
		}
		if p.Buyout != want || p.Wallet != wallet || r.Clock != workAt(time.Duration(240+seconds)*time.Second) || p.WarehouseRemaining != 2 || !reflect.DeepEqual(r, runDocument(t, []byte(encode(t, r.Input)))) {
			t.Fatal(mode, p, r.Summary)
		}
		auditBusiness(t, r.Journal, r.Receipts)
	}
}
func lastWork(r scenarioResult) *workChange { return r.Journal[len(r.Journal)-1].Changes.Work }

func TestVariantsPlan(t *testing.T) {
	for _, test := range []struct {
		start  int
		mode   string
		credit int
	}{{21, "plan", 3}, {22, "draft", 1}, {22, "plan", 2}, {23, "plan", 1}, {24, "speed", 0}, {21, "taken", 0}, {21, "rent", 0}} {
		r := exchangeRun(t, "m15")
		m, at := continueRun(t, r.Input)
		for i := 0; i < test.start; i++ {
			submit(t, m, prepare(fmt.Sprint("prep", i), "B", at, m.version, 10, 0, 0), "accepted")
			at += time.Minute + 1
			advanceTo(m, t, workAt(at-1))
		}
		if test.mode == "rent" {
			submit(t, m, personal(m, "oven", at, soloRequest{Profile: "B", Action: "rent", Fast: 1, Portions: 1}), "accepted")
			at += 190*time.Second + 1
		} else {
			paid(t, m, "first", at, "B", storage(), 1, 1, "")
			at += 10*time.Second + 1
		}
		advanceTo(m, t, workAt(at-1))
		o := r.Board["B"][0]
		if test.mode == "taken" {
			paid(t, m, "other", at, "C", o, 0, 0, "")
			at++
		}
		var start event
		if test.mode == "draft" {
			submit(t, m, prepare("draft", "B", at, m.version, 10, 0, 0), "accepted")
			at += 7 * time.Second
			advanceTo(m, t, workAt(at-1))
			start = personal(m, "choice", at, soloRequest{Profile: "B", Action: "replace", Job: "draft", Offer: &o, Fast: 1, Lunch: "plan"})
			submit(t, m, start, "accepted")
		} else {
			start = pick("choice", at, m.version, "B", o, 1, 0)
			start.Choose.Lunch = "plan"
			if test.credit == 0 {
				reason := "недоступен"
				if test.mode == "taken" {
					reason = "обновите"
				}
				if test.mode == "rent" {
					reason = "две половины"
				}
				refuse(t, m, start, reason)
				if m.world.inventory.Profiles["B"].Satiety != 1 {
					t.Fatal(last(m))
				}
				if test.mode == "taken" {
					auditBusiness(t, m.journal, m.receipts)
					continue
				}
				at++
				start = paid(t, m, "speed", at, "B", o, 1, 0, "")
			} else {
				submit(t, m, start, "accepted")
			}
		}
		old := m.world.inventory.Profiles["B"]
		end := at + 190*time.Second
		advanceTo(m, t, workAt(end))
		p := m.world.inventory.Profiles["B"]
		if p.Wallet != old.Wallet+5 || p.Buyout != old.Buyout+test.credit || p.Satiety != 0 || last(m).Changes.Shift.Action != "paid" || m.world.inventory.Bakeries[0].Bread != 4 {
			t.Fatal(test, p)
		}
		if test.credit > 0 && (last(m).Changes.Shift.Meal.Credit != test.credit || p.LastMeal != workAt(end)) {
			t.Fatal(last(m))
		}
		start.ID, start.At = "anotherDevice", workAt(end+1)
		if submit(t, m, start, "accepted").Original == 0 {
			t.Fatal("repeat")
		}
		if test.mode == "draft" {
			submit(t, m, personal(m, "resume", end+2, soloRequest{Profile: "B", Job: "draft", Action: "resume"}), "accepted")
			advanceTo(m, t, workAt(end+time.Minute))
			if m.world.inventory.Profiles["B"].Buyout != 24 {
				t.Fatal(last(m))
			}
		}
		auditBusiness(t, m.journal, m.receipts)
	}
	m := earn(t, 0, "A")
	submit(t, m, closeAt(m, "close", 1, "home"), "accepted")
	if m.world.inventory.Profiles["A"].planCredit() != 0 {
		t.Fatal("closed")
	}
	m = earn(t, 0, "A")
	b := m.world.inventory.Profiles["A"].Business
	submit(t, m, personal(m, "self", 1, soloRequest{Profile: "A", Action: "bake", Bakery: b}), "accepted")
	advanceTo(m, t, workAt(5*time.Minute))
	submit(t, m, closeAt(m, "close", 5*time.Minute+1, "home"), "accepted")
	paid(t, m, "start", 5*time.Minute+2, "A", storage(), 1, 1, "")
	advanceTo(m, t, workAt(6*time.Minute))
	e := pick("closed", 7*time.Minute, m.version, "A", storage(), 1, 0)
	e.Choose.Lunch = "plan"
	refuse(t, m, e, "недоступен")
	auditBusiness(t, m.journal, m.receipts)
}
func TestVariantsWindow(t *testing.T) {
	for _, early := range []bool{false, true} {
		m := earn(t, 0, "A")
		b := m.world.inventory.Profiles["A"].Business
		submit(t, m, personal(m, "own", 1, soloRequest{Profile: "A", Action: "bake", Bakery: b}), "accepted")
		advanceTo(m, t, workAt(5*time.Minute))
		submit(t, m, sellAt("bread", 6*time.Minute, m.version, saleRequest{Action: "home", Profile: "A", Bakery: b, Quantity: 4}), "accepted")
		for i := 0; i < 5; i++ {
			at := time.Duration(7+i*2) * time.Minute
			submit(t, m, personal(m, fmt.Sprint("train", i), at, soloRequest{Profile: "A", Action: "train"}), "accepted")
			advanceTo(m, t, workAt(at+time.Minute))
		}
		at := 8 * time.Hour
		paid(t, m, "a", at-time.Minute, "A", storage(), 1, 1, "")
		advanceTo(m, t, workAt(at-11*time.Second))
		paid(t, m, "b", at-10*time.Second, "A", storage(), 1, 0, "pattern")
		advanceTo(m, t, workAt(at))
		if p := m.world.inventory.Profiles["A"]; p.LastMeal != workAt(at) || p.Exercises != 8 {
			t.Fatal(p)
		}
		at += quotaPeriod
		advanceTo(m, t, workAt(at-time.Hour))
		paid(t, m, "c", at-2*time.Minute, "A", storage(), 1, 1, "")
		advanceTo(m, t, workAt(at-10*time.Second))
		if early {
			e := pick("early", at-time.Second, m.version, "A", storage(), 1, 0)
			e.Choose.Lunch = "pattern"
			deliver(m, t, e)
			at -= time.Second
		}
		choice := "pattern"
		if early {
			choice = ""
		}
		paid(t, m, "d", at, "A", storage(), 1, 0, choice)
		if early && m.journal[len(m.journal)-2].Error != "окно обеда закрыто" {
			t.Fatal(last(m))
		}
		advanceTo(m, t, workAt(at+10*time.Second))
		p := m.world.inventory.Profiles["A"]
		if early && p.Exercises != 8 || !early && (p.Exercises != 11 || p.LastMeal != workAt(at+10*time.Second)) {
			t.Fatal(p)
		}
		auditBusiness(t, m.journal, m.receipts)
	}
	m, at := continueRun(t, pairRun(t, "sale").Input)
	// D bought four portions and has no enterprise. A can fund another shift.
	b := "owned/shop"
	submit(t, m, arrival("return", workAt(at), "A", m.version), "accepted")
	at++
	submit(t, m, businessAt("stock", at, m.version, businessRequest{Profile: "A", Bakery: b, Purchase: &grainOrder{1, 1, 1}}), "accepted")
	submit(t, m, hireEvent("offer", at+1, m.version, post(m, at+time.Hour, 5)), "accepted")
	paid(t, m, "meal", at+2, "D", m.world.inventory.board("D")[0], 4, 2, "pattern")
	advanceTo(m, t, workAt(at+time.Minute))
	if p := m.world.inventory.Profiles["D"]; p.Exercises != 3 || p.Food.Spent != 4 || p.Bread != 2 {
		t.Fatal(p)
	}
	auditBusiness(t, m.journal, m.receipts)
}

func TestVariantsQuota(t *testing.T) {
	m := earn(t, 0, "D")
	submit(t, m, arrival("enterD", workAt(1), "D", m.version), "accepted")
	at := time.Second
	for i := 1; i <= 45; i++ {
		if (i > 1 && i <= 40 && (i-1)%6 == 0) || i == 41 {
			at += 25 * time.Hour
			advanceTo(m, t, workAt(at-1))
		}
		if i == 45 {
			p := m.world.inventory.Profiles["A"]
			if p.Wallet != 44 || p.WarehouseRemaining != 2 || m.world.inventory.Fund != 0 {
				t.Fatal(p)
			}
		}
		submit(t, m, startOrder(fmt.Sprint("job", i), "A", at, m.version), "accepted")
		at += time.Minute
		advanceTo(m, t, workAt(at-1))
		if i == 45 {
			submit(t, m, startOrder("last", "A", at, m.version+1), "accepted")
			advanceTo(m, t, workAt(at+time.Minute))
			at += time.Minute + 1
			break
		}
		at += 2
		advanceTo(m, t, workAt(at-1))
	}
	inv := m.world.inventory
	if inv.Profiles["A"].Wallet != 46 || inv.Sources.WarehouseCoins != 46 {
		t.Fatal(inv)
	}
	refuse(t, m, startOrder("seven", "A", at, m.version), "квота")
	h := hiring{Profile: "D", Action: "post", Bakery: "bakery-1", Until: workAt(at + time.Hour), Wage: 5}
	submit(t, m, hireEvent("vacancy", at+1, m.version, h), "accepted")
	submit(t, m, hireEvent("job", at+2, m.version, acceptPlace(h, "vacancy", "A")), "accepted")
	auditBusiness(t, m.journal, m.receipts)
}
func TestVariantsBookings(t *testing.T) {
	for _, mode := range []string{"manual", "auto"} {
		for _, buyers := range []int{1, 2} {
			m, at, q := startBooking(t, mode)
			q.Quantity, q.Total = 4/buyers, 8/buyers
			for j := 0; j < buyers; j++ {
				q.Profile = []string{"D", "E"}[j]
				at++
				submit(t, m, bookAt(m, "order"+q.Profile, at, q), "accepted")
			}
			inv := m.world.inventory
			if inv.Bookings != 8 {
				t.Fatal(inv)
			}
			if mode == "manual" {
				if len(inv.Shifts) != 0 || inv.Collections[q.Bakery].Locked {
					t.Fatal(inv)
				}
				submit(t, m, bookAt(m, "back", at+1, bookingRequest{Profile: q.Profile, Action: "withdraw", Bakery: q.Bakery, Collection: q.Collection, Order: "order" + q.Profile}), "accepted")
				submit(t, m, bookAt(m, "restore", at+2, q), "accepted")
			} else if len(inv.Shifts) != 1 || inv.Shifts[q.Collection].Hidden || inv.ShiftObligations != 5 {
				t.Fatal(inv)
			}
			submit(t, m, bookAt(m, "stop", at+3, bookingRequest{Profile: "A", Action: "cancel", Collection: q.Collection, Bakery: q.Bakery}), "accepted")
			inv = m.world.inventory
			if inv.Bookings+inv.ShiftObligations != 0 || inv.Profiles["D"].Wallet != 8 || inv.Profiles["E"].Wallet != 8 || inv.Bakeries[0].Cash != 10 {
				t.Fatal(inv)
			}
			auditBusiness(t, m.journal, m.receipts)
		}
	}
}
func TestVariantsTariffs(t *testing.T) {
	for _, price := range []int{39, 18, 0} {
		m, at := capital(t, price, 39-price)
		e := roomAt("pay", at, m.version, quote("room", price, 0, 0))
		row := submit(t, m, e, "accepted")
		e.ID, e.At = "retry", workAt(at+1)
		if submit(t, m, e, "accepted").Original != row.Position || m.world.inventory.Fund != price/2 || m.world.inventory.Sources.Withdrawals != price-price/2 {
			t.Fatal(last(m))
		}
		auditBusiness(t, m.journal, m.receipts)
	}
	m := earn(t, 2)
	e := rental("oven", 2*time.Minute+1, m.version)
	row := submit(t, m, e, "accepted")
	e.ID, e.At = "repeat", workAt(2*time.Minute+2)
	if submit(t, m, e, "accepted").Original != row.Position || m.world.inventory.Fund != 0 || m.world.inventory.Sources.Withdrawals != 2 {
		t.Fatal(last(m))
	}
	auditBusiness(t, m.journal, m.receipts)
}

func TestVariantsRentalBoundary(t *testing.T) {
	m, at := continueRun(t, exchangeRun(t, "m15").Input)
	submit(t, m, personal(m, "oven", at, soloRequest{Profile: "B", Action: "rent", Fast: 1, Portions: 1}), "accepted")
	for n := 1; n <= 5; n++ {
		submit(t, m, tap(fmt.Sprint("press", n), "B", "oven", n, at+time.Duration(n), m.version), "accepted")
	}
	j := m.world.inventory.Profiles["B"].Trial.Active
	next := at + 5 + 6*time.Second
	if j.Progress != 10 || j.Touches != 5 || j.Next != workAt(next) {
		t.Fatal(j)
	}
	refuse(t, m, tap("again", "B", "oven", 5, at+6, m.version), "касание 6")
	submit(t, m, tap("more", "B", "oven", 6, at+7, m.version), "accepted")
	advanceTo(m, t, workAt(next-1))
	if m.world.inventory.Profiles["B"].Trial.Active.Progress != 11 {
		t.Fatal(last(m))
	}
	advanceTo(m, t, workAt(next))
	if m.world.inventory.Profiles["B"].Trial.Active.Progress != 12 {
		t.Fatal(last(m))
	}
	advanceTo(m, t, workAt(next+28*6*time.Second))
	if p := m.world.inventory.Profiles["B"]; p.Trial.Free != 4 || p.Experience != 2 || p.Satiety != 1 {
		t.Fatal(p)
	}
	auditBusiness(t, m.journal, m.receipts)
}
