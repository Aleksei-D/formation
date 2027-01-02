package model

import (
	"bytes"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"
)

func amount(n int) *int { return &n }
func quote(mode string, price, stake, left int) *openingQuote {
	grain := 0
	if mode != "room" {
		grain = 1
	}
	return &openingQuote{mode, &price, amount(grain + stake), &grain, amount(grain), &stake, &left}
}
func businessAt(id string, at time.Duration, v uint64, b businessRequest) event {
	return event{ID: id, At: workAt(at), Operation: Operation{Intent: id, Expected: &v, Business: &b}}
}
func roomAt(id string, at time.Duration, v uint64, q *openingQuote) event {
	return businessAt(id, at, v, businessRequest{Profile: "A", Open: q})
}

func bakeryRun(t *testing.T, name string) scenarioResult {
	t.Helper()
	data, err := os.ReadFile("testdata/bakery-" + name + ".json")
	if err != nil {
		t.Fatal(err)
	}
	r := runDocument(t, data)
	if !strings.Contains(r.Summary, "При открытии мира выдано на зарплаты 0 монет, зерна 0.") || !strings.Contains(r.Summary, fmt.Sprintf("касса %d, целевые средства 0, зерно %d,", r.Inventory.Bakeries[0].Cash, r.Inventory.Bakeries[0].Grain)) {
		t.Fatal(r.Summary)
	}
	for _, a := range r.Actions {
		if a.Error != "" {
			t.Fatal(a)
		}
	}
	auditBusiness(t, r.Journal, r.Receipts)
	if !reflect.DeepEqual(r, runDocument(t, []byte(encode(t, r.Input)))) {
		t.Fatal("replay")
	}
	return r
}

func auditBusiness(t *testing.T, rows []entry, receipts []outcome) {
	t.Helper()
	issued, removed, reserved, fund, grain, bread, credits, ri := 0, 0, 0, 0, 0, 0, 0, 0
	money := map[string]int{}
	var v uint64
	obligations := 0
	for i, r := range rows {
		inv := r.Inventory
		if r.Position != i+1 || v != r.Before {
			t.Fatal("sequence", i)
		}
		if r.Original == 0 {
			x := receipts[ri]
			ri++
			if !reflect.DeepEqual(x.Solo, r.Changes.Solo) || !reflect.DeepEqual(x.Booking, r.Changes.Booking) || !reflect.DeepEqual(x.Close, r.Changes.Close) || !reflect.DeepEqual(x.Sale, r.Changes.Sale) || !reflect.DeepEqual(x.Shift, r.Changes.Shift) || x.Position != r.Position || x.State != r.After || x.ID != r.Intent || x.Status != r.Status || x.Error != r.Error || !reflect.DeepEqual(x.Business, r.Changes.Business) || !reflect.DeepEqual(x.Trial, r.Changes.Trial) || !reflect.DeepEqual(x.Food, r.Changes.Food) || !reflect.DeepEqual(x.Work, r.Changes.Work) {
				t.Fatal("receipt", i)
			}
		} else if rows[r.Original-1].Intent != r.Intent {
			t.Fatal("reference", i)
		}
		if r.Status != "accepted" || r.Original != 0 {
			if !reflect.DeepEqual(inv, rows[i-1].Inventory) || !reflect.DeepEqual(r.Changes, changes{}) {
				t.Fatal("unexpected movement", i)
			}
		} else {
			v++
		}
		if v != r.After {
			t.Fatal("version", i)
		}
		for _, g := range r.Changes.Grants {
			grain += g.Grain
			credits += g.WagesOnly
		}
		if w := r.Changes.Work; w != nil {
			if w.Reserved == 1 {
				if fund > 0 {
					fund--
					if w.Source != "fund" {
						t.Fatal(i)
					}
				} else {
					issued++
					if w.Source != "emission" {
						t.Fatal(i)
					}
				}
			}
			money[w.Profile] += w.Paid
			reserved += w.Reserved
		}
		if c := r.Changes.Trial; c != nil {
			money[c.Profile] += c.Payment - c.Oven - c.Grain
			money[c.Recipient] -= c.Payment
			removed += c.Oven + c.Grain
			grain += c.Reserved
			bread += c.Produced
		}
		if c := r.Changes.Food; c != nil {
			bread -= len(c.Opened)
		}
		if c := r.Changes.Business; c != nil {
			share := c.Room / 2
			if c.Fund != share || c.Removed != c.Room-share+c.Grain || c.Wallet != inv.Profiles[c.Profile].Wallet {
				t.Fatal("tariff", i)
			}
			fund += share
			removed += c.Room - share + c.Grain
			grain += c.Grain
			money[c.Profile] -= c.Room + c.Transfer
		}
		if h := r.Changes.Shift; h != nil {
			s := h.Place
			switch h.Action {
			case "posted":
				if h.Second != nil {
					obligations += h.Second.wage()
				}
				obligations += s.wage()
			case "expired":
				obligations -= s.wage()
			case "paid":
				obligations -= s.wage()
				grain -= s.units()
				bread += 4 * s.units()
				money[s.Worker] += s.wage()
			}
		}
		if c := r.Changes.Solo; c != nil {
			grain += c.Grain
			for _, s := range c.Released {
				obligations -= s.wage()
			}
		}
		if obligations != inv.ShiftObligations {
			t.Fatal("payroll", i)
		}
		if c := r.Changes.Sale; c != nil {
			money[c.Recipient] -= c.Payment
		}
		if c := r.Changes.Close; c != nil {
			money[c.Profile] += c.Refund
			grain -= c.Grain
			bread -= c.Bread
			removed += c.Removed
		}
		if c := r.Changes.Booking; c != nil {
			for _, o := range c.Orders {
				switch c.Action {
				case "book":
					money[o.Buyer] -= o.Cost
				case "withdraw", "refund":
					money[o.Buyer] += o.Cost
				}
			}
		}
		funds := 0
		for _, c := range inv.Collections {
			for _, o := range c.Orders {
				funds += o.Cost
			}
		}
		if funds != inv.Bookings {
			t.Fatal("buyer funds", i)
		}
		sum, loaves, stock := inv.Fund+inv.Reserved+inv.Bookings+inv.ShiftObligations, 0, 0
		for id, p := range inv.Profiles {
			if p.Wallet != money[id] || p.Wallet < 0 || p.Bread < 0 {
				t.Fatal("wallet", i)
			}
			sum += p.Wallet
			loaves += p.Bread
			if p.Food != nil && p.Satiety+p.Food.Spent != 2*p.Food.Eaten {
				t.Fatal("satiety", i)
			}
			if s := p.Trial; s != nil {
				if p.GrainRemaining+len(s.Releases) != 3 {
					t.Fatal("quota", i)
				}
				loaves += s.Free
				for _, l := range s.Lots {
					loaves += l.Quantity
				}
				if s.Active != nil {
					stock += s.Active.Grain
				}
			}
		}
		for _, b := range inv.Bakeries {
			if inv.listed(b.ID) > b.Bread || b.Cash < 0 || b.WagesOnly < 0 || b.Grain < 0 || b.Grain > 6 || inv.Profiles[b.Owner].Business != b.ID {
				t.Fatal("bakery", i)
			}
			sum += b.Cash + b.WagesOnly
			n, hold, future := inv.held(b.ID)
			if b.Grain+hold > 6 || b.Bread+future > 16 || n > 2 {
				t.Fatal(i)
			}
			stock += b.Grain + hold
			loaves += b.Bread
		}
		if stock != grain || bread != loaves || reserved != inv.Reserved || fund != inv.Fund || removed != inv.Sources.Withdrawals || issued != inv.Sources.WarehouseCoins || sum != credits+issued-removed {
			t.Fatal("inventory", r.Position, r.Intent)
		}
	}
	if ri != len(receipts) {
		t.Fatal("extra receipt")
	}
}

func TestBusinessAC01And02(t *testing.T) {
	r := bakeryRun(t, "m1")
	prefix := foodRun(t, "m1")
	if !reflect.DeepEqual(r.Input.Actions[:len(prefix.Input.Actions)], prefix.Input.Actions) || !reflect.DeepEqual(r.Journal[:195], prefix.Journal) || !reflect.DeepEqual(r.Receipts[:193], prefix.Receipts) {
		t.Fatal("prefix changed")
	}
	wait := r.Journal[len(r.Journal)-4]
	p := wait.Inventory.Profiles["A"]
	if wait.After != 909 || p.Buyout != 39 || p.PreparationUsed || p.Food.Elapsed != 4080*time.Second || p.Business != "" || p.Experience != 1 {
		t.Fatal(wait)
	}
	opened := r.Journal[len(r.Journal)-3]
	p = opened.Inventory.Profiles["A"]
	if opened.After != 910 || p.Wallet != 0 || !p.PreparationUsed || p.GrainRemaining != 1 || p.Trial.Lots["lot1"] != (lot{2, 3, 2}) || trialLeft(r.Journal[len(r.Journal)-2].Inventory.Profiles["A"]) != 3 {
		t.Fatal(opened)
	}
	a := r.Inventory.Profiles["A"]
	b := r.Inventory.Bakeries[0]
	if r.State != 912 || a.Bread != 3 || trialLeft(a) != 0 || b.Cash != 5 || b.Grain != 1 || b.WagesOnly != 0 || b.Bread != 0 || r.Inventory.Profiles["B"].Wallet != 4 || r.Inventory.Sources.Withdrawals != 3 {
		t.Fatal(r.Summary)
	}
	input := r.Input
	sale := purchaseOf(2, 1, 2)
	sale.Buy.Lot = "lot1"
	e := trialEvent("more", 0, 910, sale)
	e.At = r.Clock
	input.Actions = append(input.Actions[:len(input.Actions)-3:len(input.Actions)-3], action{Register: &e}, action{Advance: &e.At})
	alt, err := simulate(input)
	if err != nil {
		t.Fatal(err)
	}
	a = alt.Inventory.Profiles["A"]
	if a.Wallet != 2 || alt.Inventory.Profiles["B"].Wallet != 2 || a.Trial.Lots["lot1"] != (lot{3, 2, 2}) || alt.Inventory.Bakeries[0].Cash != 5 {
		t.Fatal(alt.Summary)
	}
	auditBusiness(t, alt.Journal, alt.Receipts)
}

// All funds and credits are earned through the clock. Leave a clear quota
// window after the last shift.
func capital(t *testing.T, n, credits int) (*timeline, time.Duration) {
	m := earn(t, 0)
	at := time.Nanosecond
	for i := 0; i < n; i++ {
		if i > 0 && i%6 == 0 {
			at += 25 * time.Hour
			advanceTo(m, t, workAt(at-1))
		}
		submit(t, m, startOrder(fmt.Sprintf("earn%d", i), "A", at, m.version), "accepted")
		at += time.Minute + 1
		advanceTo(m, t, workAt(at-1))
	}
	at += 25 * time.Hour
	advanceTo(m, t, workAt(at-1))
	for i := 0; i < credits; i++ {
		base := 10
		if i >= 24 {
			base = 30
		}
		submit(t, m, prepare(fmt.Sprintf("prep%d", i), "A", at, m.version, base, 0, 0), "accepted")
		at += time.Duration(base)*6*time.Second + 1
		advanceTo(m, t, workAt(at-1))
	}
	return m, at
}

func TestBusinessAC03Prices(t *testing.T) {
	for _, pair := range [][2]int{{0, 39}, {21, 18}, {24, 15}, {39, 0}} {
		price := pair[1]
		for i, mode := range []string{"room", "grain", "hire"} {
			cost := price + []int{0, 1, 6}[i]
			m, at := capital(t, cost, pair[0])
			if m.world.inventory.Profiles["A"].roomPrice() != price {
				t.Fatal(pair)
			}
			c := submit(t, m, roomAt("own", at, m.version, quote(mode, price, []int{0, 0, 5}[i], 0)), "accepted").Changes.Business
			if c.Removed != price-price/2+min(i, 1) || c.Wallet != 0 || c.Fund != price/2 || c.Cash != []int{0, 0, 5}[i] || c.Grain != min(i, 1) {
				t.Fatal(c)
			}
			auditBusiness(t, m.journal, m.receipts)
		}
	}
	m, at := capital(t, 26, 21)
	c := submit(t, m, roomAt("own", at, m.version, quote("hire", 18, 5, 2)), "accepted").Changes.Business
	if c.Cash != 5 || c.Wallet != 2 || c.Fund != 9 || c.Removed != 10 {
		t.Fatal(c)
	}
	m, at = capital(t, 44, 0)
	refuse(t, m, roomAt("short", at, m.version, quote("hire", 39, 5, 0)), "личных")
	submit(t, m, roomAt("other", at+1, m.version, quote("hire", 39, 4, 0)), "accepted")
}

func TestBusinessAC04And05(t *testing.T) {
	r := bakeryRun(t, "m3")
	inv := r.Inventory
	if r.State != 557 || inv.Fund != 18 || inv.Reserved != 0 || inv.Sources.WarehouseCoins != 45 || inv.Sources.Withdrawals != 21 || inv.Bakeries[0].Cash != 5 || inv.Profiles["B"].Wallet != 1 {
		t.Fatal(r.Summary)
	}
	m := clock(t, r.Input.Initial)
	m.warehouse = true
	for _, a := range r.Input.Actions {
		if a.Register != nil {
			deliver(m, t, *a.Register)
		} else {
			advanceTo(m, t, *a.Advance)
		}
	}
	now, _ := utc(midnight)
	at := m.now.Sub(now) + 1
	for i := 1; i < 20; i++ {
		who := string(rune('B' + i/5))
		if i%5 == 0 {
			submit(t, m, arrival("in"+who, workAt(at), who, m.version), "accepted")
			at++
		}
		w := submit(t, m, startOrder(fmt.Sprintf("extra%d", i), who, at, m.version), "accepted").Changes.Work
		if (i == 19) != (w.Source == "emission") {
			t.Fatal(i, w)
		}
		at += time.Minute + 1
		advanceTo(m, t, workAt(at-1))
	}
	if m.world.inventory.Fund != 0 || m.world.inventory.Sources.WarehouseCoins != 46 {
		t.Fatal(last(m))
	}
	auditBusiness(t, m.journal, m.receipts)

	m, at = capital(t, 39, 0)
	submit(t, m, startOrder("busy", "A", at, m.version), "accepted")
	refuse(t, m, roomAt("future", at+1, m.version, quote("grain", 39, 0, 0)), "личных")
	submit(t, m, roomAt("own", at+2, m.version, quote("room", 39, 0, 0)), "accepted")
	advanceTo(m, t, workAt(at+time.Minute))
	if last(m).Changes.Work.Paid != 1 || m.world.inventory.Profiles["A"].Wallet != 1 || m.world.inventory.Fund != 19 {
		t.Fatal(last(m))
	}
	auditBusiness(t, m.journal, m.receipts)
}

func continueRun(t *testing.T, in scenario) (*timeline, time.Duration) {
	t.Helper()
	m := clock(t, in.Initial)
	m.warehouse = true
	for _, a := range in.Actions {
		if a.Register != nil {
			deliver(m, t, *a.Register)
		} else {
			advanceTo(m, t, *a.Advance)
		}
	}
	zero, _ := utc(midnight)
	return m, m.now.Sub(zero) + 1
}

func grainAt(m *timeline, id string, at time.Duration, n int) event {
	return businessAt(id, at, m.version, businessRequest{Profile: "A", Bakery: m.world.inventory.Profiles["A"].Business, Purchase: &grainOrder{n, 1, n}})
}

func TestBusinessAC06(t *testing.T) {
	m, at := continueRun(t, bakeryRun(t, "m1").Input)
	submit(t, m, grainAt(m, "next", at, 1), "accepted")
	edge := trialT + 24*time.Hour
	advanceTo(m, t, workAt(edge-2))
	refuse(t, m, grainAt(m, "early", edge-1, 1), "квота")
	e := grainAt(m, "exact", edge, 1)
	*e.Expected++
	submit(t, m, e, "accepted")
	if m.world.inventory.Bakeries[0].Grain != 3 || m.world.inventory.Profiles["A"].GrainRemaining != 0 {
		t.Fatal(last(m))
	}
	auditBusiness(t, m.journal, m.receipts)

	m = earn(t, 6, "A")
	at = 6*time.Minute + 1
	b := businessRequest{Profile: "A", Bakery: m.world.inventory.Profiles["A"].Business}
	refuse(t, m, grainAt(m, "protected", at, 1), "кассе")
	b.Withdraw = amount(1)
	refuse(t, m, businessAt("protected-money", at+1, m.version, b), "кассы")
	b.Deposit, b.Withdraw = amount(6), nil
	submit(t, m, businessAt("in", at+2, m.version, b), "accepted")
	b.Deposit, b.Withdraw = nil, amount(1)
	submit(t, m, businessAt("out", at+3, m.version, b), "accepted")
	e = grainAt(m, "two", at+4, 2)
	c := submit(t, m, e, "accepted").Changes.Business
	if c.Cash != 3 || c.Wallet != 1 || c.Removed != 2 || c.Fund != 0 {
		t.Fatal(c)
	}
	edge = at + 4 + 24*time.Hour
	advanceTo(m, t, workAt(edge-1))
	v := m.version
	if len(m.pending) != 2 || m.pending[0].Deadline.Job == m.pending[1].Deadline.Job {
		t.Fatal(m.pending)
	}
	advanceTo(m, t, workAt(edge))
	if m.version != v+2 || m.world.inventory.Profiles["A"].GrainRemaining != 3 {
		t.Fatal(last(m))
	}
	refuse(t, m, grainAt(m, "too-many", edge+1, 2), "места")
	submit(t, m, grainAt(m, "sixth", edge+2, 1), "accepted")
	refuse(t, m, grainAt(m, "seventh", edge+3, 1), "места")
	if m.world.inventory.Bakeries[0].WagesOnly != 15 {
		t.Fatal(last(m))
	}
	auditBusiness(t, m.journal, m.receipts)
}

func TestBusinessAC07(t *testing.T) {
	raw, err := os.ReadFile("testdata/bakery-m1.json")
	if err != nil {
		t.Fatal(err)
	}
	for _, replace := range []string{`"deposit":1.5`, `"deposit":6,"recipient":"B"`, `"deposit":null`} {
		var buf bytes.Buffer
		if RunScenario(strings.NewReader(strings.ReplaceAll(string(raw), `"deposit":6`, replace)), &buf) == nil || buf.Len() != 0 {
			t.Fatal(replace)
		}
	}
	m := clock(t, beforeT)
	m.warehouse = true
	deliver(m, t, deadline("world", midnight, "A"))
	advanceTo(m, t, midnight)
	refuse(t, m, roomAt("absent", 1, 1, quote("room", 39, 0, 0)), "вход")
	m = earn(t, 0, "A")
	refuse(t, m, roomAt("initial", 1, m.version, quote("room", 39, 0, 0)), "открыто")
	b := businessRequest{Profile: "A", Bakery: m.world.inventory.Profiles["A"].Business}
	for i, n := range []int{0, -1, 1} {
		b.Deposit = amount(n)
		refuse(t, m, businessAt(fmt.Sprint("bad", i), time.Duration(2+i), m.version, b), "сумма")
	}
	b.Bakery = "other"
	refuse(t, m, businessAt("wrong", 5, m.version, b), "доступа")
	b.Bakery = m.world.inventory.Profiles["A"].Business
	submit(t, m, arrival("other", workAt(6), "B", m.version), "accepted")
	b.Profile = "B"
	refuse(t, m, businessAt("foreign", 7, m.version, b), "доступа")
	m, at := capital(t, 45, 0)
	bad := quote("hire", 39, 5, 0)
	bad.Grain = amount(2)
	for i, q := range []*openingQuote{bad, quote("hire", 38, 5, 0), quote("hire", 39, 0, 0), quote("room", 39, 0, 5)} {
		refuse(t, m, roomAt(fmt.Sprint("err", i), at, m.version, q), "")
		at++
	}
	refuse(t, m, roomAt("old", at, m.version-1, quote("room", 39, 0, 6)), "версия")
	at++
	for i := 0; i < 3; i++ {
		id := fmt.Sprintf("oven%d", i)
		submit(t, m, rental(id, at, m.version), "accepted")
		refuse(t, m, roomAt("busy"+id, at+1, m.version, quote("room", 39, 0, 0)), "завершения")
		at += 4*time.Minute + 1
		advanceTo(m, t, workAt(at-1))
		submit(t, m, trialEvent("take"+id, at, m.version, trialOps{Home: &portion{"A", id, 4}}), "accepted")
		at++
	}
	refuse(t, m, roomAt("full", at, m.version, quote("grain", 36, 0, 2)), "квота")
	submit(t, m, roomAt("only", at+1, m.version, quote("room", 36, 0, 3)), "accepted")
	refuse(t, m, roomAt("again", at+2, m.version, quote("room", 39, 0, 0)), "открыто")
	refuse(t, m, rental("no", at+3, m.version), "рабочего")
	refuse(t, m, prepare("no2", "A", at+4, m.version, 10, 0, 0), "недоступна")
	submit(t, m, startOrder("still", "A", at+5, m.version), "accepted")
	auditBusiness(t, m.journal, m.receipts)
	m, at = capital(t, 0, 38)
	submit(t, m, prepare("last", "A", at, m.version, 30, 0, 0), "accepted")
	at += 3 * time.Minute
	advanceTo(m, t, workAt(at-2))
	refuse(t, m, roomAt("before", at-1, m.version, quote("room", 0, 0, 0)), "завершения")
	submit(t, m, roomAt("at", at, m.version+1, quote("room", 0, 0, 0)), "accepted")
}

func TestBusinessAC08(t *testing.T) {
	for _, reverse := range []bool{false, true} {
		var want string
		for _, stepped := range []bool{false, true} {
			m, at := capital(t, 45, 0)
			a := roomAt("one", at, m.version, quote("hire", 39, 5, 0))
			b := roomAt("two", at, m.version, quote("hire", 39, 4, 1))
			if reverse {
				a, b = b, a
			}
			deliver(m, t, a, b)
			advanceTo(m, t, a.At)
			if last(m).Status != "rejected" || m.world.inventory.Profiles["A"].Business != "owned/"+a.Intent {
				t.Fatal(last(m))
			}
			submit(t, m, grainAt(m, "grain", at+1, 2), "accepted")
			a.ID, a.At = "repeat", workAt(at+2)
			if submit(t, m, a, "accepted").Original == 0 {
				t.Fatal("repeat")
			}
			b.ID, b.At = "repeat2", workAt(at+3)
			if submit(t, m, b, "rejected").Original == 0 {
				t.Fatal("repeat2")
			}
			b.ID, b.Intent, b.At = "altered", a.Intent, workAt(at+4)
			submit(t, m, b, "conflict")
			if stepped {
				advanceTo(m, t, workAt(at+24*time.Hour))
			}
			advanceTo(m, t, workAt(at+24*time.Hour+1))
			auditBusiness(t, m.journal, m.receipts)
			if stepped && want != encode(t, m.journal) {
				t.Fatal("jump")
			}
			want = encode(t, m.journal)
		}
	}
}
func TestBusinessAC06And08OrderAndRepeat(t *testing.T) {
	m := earn(t, 6, "A")
	at := 6*time.Minute + 1
	id := m.world.inventory.Profiles["A"].Business
	deposit := businessAt("deposit", at, m.version, businessRequest{Profile: "A", Bakery: id, Deposit: amount(6)})
	in := submit(t, m, deposit, "accepted")
	withdraw := businessAt("withdraw", at+1, m.version, businessRequest{Profile: "A", Bakery: id, Withdraw: amount(1)})
	out := submit(t, m, withdraw, "accepted")
	buy := grainAt(m, "buy3", at+2, 3)
	order := submit(t, m, buy, "accepted")
	if c := order.Changes.Business; c.Grain != 3 || c.Cash != 2 || c.Removed != 3 || c.Fund != 0 || len(order.Inventory.Profiles["A"].Trial.Releases) != 3 {
		t.Fatal(order)
	}
	edge := at + 2 + 24*time.Hour
	advanceTo(m, t, workAt(edge-1))
	if m.world.inventory.Profiles["A"].GrainRemaining != 0 || len(m.pending) != 3 {
		t.Fatal(m.pending)
	}
	v := m.version
	advanceTo(m, t, workAt(edge))
	if m.version != v+3 || m.world.inventory.Profiles["A"].GrainRemaining != 3 || len(m.pending) != 0 {
		t.Fatal(last(m))
	}
	for i, e := range []event{deposit, withdraw, buy} {
		before, queue := encode(t, m.world.inventory), encode(t, m.pending)
		e.ID, e.At = "retry/"+e.ID, workAt(edge+time.Duration(i)+1)
		r := submit(t, m, e, "accepted")
		if r.Original != []int{in.Position, out.Position, order.Position}[i] || r.Before != r.After || before != encode(t, m.world.inventory) || queue != encode(t, m.pending) {
			t.Fatal(r)
		}
	}
	refuse(t, m, grainAt(m, "overflow", edge+4, 1), "места")
	auditBusiness(t, m.journal, m.receipts)
}

func TestBusinessAC02UsedRight(t *testing.T) {
	m, at := continueRun(t, bakeryRun(t, "m1").Input)
	row := submit(t, m, eatBread("after", "A", at, m.version), "accepted")
	if row.Changes.Food.Price != 39 || m.receipts[len(m.receipts)-1].Food.Price != 39 || row.Inventory.Profiles["A"].Buyout != 39 {
		t.Fatal(row)
	}
	auditBusiness(t, m.journal, m.receipts)
}
