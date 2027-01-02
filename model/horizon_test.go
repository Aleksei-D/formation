package model

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"testing"
	"time"
)

type caseM4 struct {
	Name         string
	Owners       int
	Leave        bool
	Return       bool
	SalesThrough int
}
type windowM4 struct {
	Day, Entries, Exits, IdleCoins, Coins, Fund, Issued, Removed int
	Shifts, Produced, Sold, Revenue                              int
	Median, PerShift, SoldShare                                  *float64
	IdleShare                                                    float64
}
type reportM4 struct {
	Case    caseM4
	Windows []windowM4
	Digest  string
}

var people = []string{"A", "B", "C", "D", "E", "F", "G", "H", "I", "J"}

func ratioM4(n, d int) *float64 {
	if d == 0 {
		return nil
	}
	r := float64(n) / float64(d)
	return &r
}

func observeM4(m *timeline, day int) windowM4 {
	inv := m.world.inventory
	w := windowM4{Day: day, Fund: inv.Fund, Issued: inv.Sources.WarehouseCoins, Removed: inv.Sources.Withdrawals}
	lastActive := map[string]time.Time{}
	prices := []int{}
	for _, row := range m.journal {
		if row.Status != "accepted" || row.Original != 0 {
			continue
		}
		d := row.Changes
		if d.Presence != nil {
			if d.Presence.Away {
				w.Exits++
			} else {
				w.Entries++
			}
		}
		if e, ok := m.registered[row.ID]; ok && e.Open == nil {
			lastActive[e.profileID()], _ = utc(row.At)
		}
		if d.Shift != nil && d.Shift.Action == "paid" {
			w.Shifts++
			w.Produced += 4 * d.Shift.Place.units()
		}
		if s := d.Sale; s != nil && s.Payment > 0 {
			w.Revenue += s.Payment
			w.Sold += s.Delivered
			for i := 0; i < s.Delivered; i++ {
				prices = append(prices, s.Payment/s.Delivered)
			}
		}
	}
	w.Coins = inv.Fund + inv.Reserved + inv.ShiftObligations + inv.Bookings
	for id, p := range inv.Profiles {
		cash := p.Wallet
		if i := inv.bakeryIndex(p.Business); i >= 0 {
			cash += inv.Bakeries[i].Cash + inv.Bakeries[i].WagesOnly
		}
		w.Coins += cash
		if m.now.Sub(lastActive[id]) >= 7*quotaPeriod {
			w.IdleCoins += cash
		}
	}
	w.IdleShare = float64(w.IdleCoins) / float64(w.Coins)
	w.PerShift = ratioM4(w.Revenue, w.Shifts)
	w.SoldShare = ratioM4(w.Sold, w.Produced)
	if n := len(prices); n > 0 {
		slices.Sort(prices)
		w.Median = ratioM4(prices[(n-1)/2]+prices[n/2], 2)
	}
	return w
}

func beginM4(t *testing.T, n int) *timeline {
	m := clock(t, beforeT)
	m.warehouse = true
	m.exchange = true
	deliver(m, t, deadline("open", midnight, people[:n]...))
	for i, id := range people {
		deliver(m, t, arrival("join"+id, midnight, id, uint64(i+1)))
	}
	advanceTo(m, t, midnight)
	if m.version != 11 || len(m.world.inventory.Bakeries) != n {
		t.Fatal("opening")
	}
	return m
}

func warehouseDay(t *testing.T, m *timeline, day int, base time.Duration) {
	for turn := 0; turn < 6; turn++ {
		at := base + time.Duration(2*turn)*time.Minute
		// Last day's releases precede this wave. Start one ns later.
		advanceTo(m, t, workAt(at+time.Duration(day-1)))
		before := m.version
		v := before
		for _, id := range people {
			if m.world.inventory.Profiles[id].Away {
				continue
			}
			deliver(m, t, startOrder(fmt.Sprintf("w%d-%d-%s", day, turn, id), id, at+time.Duration(day), v))
			v++
		}
		advanceTo(m, t, workAt(at+time.Minute+time.Duration(day)))
		if m.version != v+10*(v-before) {
			t.Fatal("missed order", day, turn, last(m))
		}
		for _, id := range people {
			p := m.world.inventory.Profiles[id]
			if !p.Away && (p.WarehouseRemaining+len(p.Warehouse.Releases) != 6 || turn == 5 && p.WarehouseRemaining != 0 || p.Warehouse.Active != nil) {
				t.Fatal(day, turn, id, p)
			}
		}
	}
}

func tradeM4(t *testing.T, m *timeline, c caseM4, day, index int, at time.Duration) {
	advanceTo(m, t, workAt(at-1))
	b := m.world.inventory.Bakeries[index]
	if m.world.inventory.Profiles[b.Owner].Away || b.Bread == 16 {
		return
	}
	key := fmt.Sprintf("d%d-%s-", day, b.Owner)
	business := businessRequest{Profile: b.Owner, Bakery: b.ID}
	if c.Return && index == 1 && day == 30 {
		if m.world.inventory.Profiles[b.Owner].Wallet != 12 || b.Cash != 8 {
			t.Fatal("savings", b)
		}
		business.Deposit = amount(6)
		submit(t, m, businessAt(key+"return", at, m.version, business), "accepted")
		business.Deposit = nil
		at++
	}
	if b.Grain == 0 {
		// After demand stops, the owner can contribute cash but cannot sell to the system.
		if b.Cash < 6 {
			business.Deposit = amount(6)
			submit(t, m, businessAt(key+"deposit", at, m.version, business), "accepted")
			at++
			business.Deposit = nil
		}
		business.Purchase = &grainOrder{1, 1, 1}
		submit(t, m, businessAt(key+"grain", at, m.version, business), "accepted")
		at++
	}
	h := hiring{Profile: b.Owner, Bakery: b.ID, Action: "post", Wage: 5, Until: workAt(at + time.Hour)}
	postID := key + "post"
	submit(t, m, hireEvent(postID, at, m.version, h), "accepted")
	submit(t, m, hireEvent(key+"take", at+1, m.version, acceptPlace(h, postID, people[2+index])), "accepted")
	at += 5 * time.Minute
	advanceTo(m, t, workAt(at-1))
	lot := key + "lot"
	submit(t, m, sellAt(lot, at, m.version, saleRequest{Action: "list", Profile: b.Owner, Bakery: b.ID, Quantity: 4, Price: 2}), "accepted")
	if day > c.SalesThrough {
		return
	}
	for j := 0; j < 2; j++ {
		id := people[4+2*index+j]
		q := buyRoll(2, 2, m.world.inventory.Profiles[id].Wallet-4, uint64(j+1))
		q.Bakery, q.Profile, q.Lot = b.ID, id, lot
		submit(t, m, sellAt(key+id, at+time.Duration(j+1), m.version, q), "accepted")
	}
}
func horizon(t *testing.T, c caseM4) reportM4 {
	m := beginM4(t, c.Owners)
	out := reportM4{Case: c}
	for day := 1; day <= 90; day++ {
		base := time.Duration(day-1) * quotaPeriod
		if c.Leave && day == 2 {
			id := "B"
			v := m.version
			submit(t, m, event{ID: "exit", At: workAt(base), Operation: Operation{Intent: "exit", Expected: &v, Leave: &id}}, "accepted")
		}
		if c.Return && day == 30 {
			submit(t, m, arrival("return", workAt(base), "B", m.version), "accepted")
		}
		warehouseDay(t, m, day, base+time.Hour)
		for i := 0; i < c.Owners; i++ {
			tradeM4(t, m, c, day, i, base+time.Duration(2+i)*time.Hour+time.Duration(day)*time.Second)
		}
		advanceTo(m, t, workAt(base+quotaPeriod-1))
		inv := m.world.inventory
		missing := 0
		if c.Leave {
			missing = day - 1
			if c.Return {
				missing = min(missing, 28)
			}
		}
		if inv.Sources.WarehouseCoins != 60*day-6*missing || inv.Fund+inv.Reserved+inv.ShiftObligations+inv.Bookings != 0 {
			t.Fatal(day, inv)
		}
		if day == 7 || day == 30 || day == 90 {
			w := observeM4(m, day)
			shifts := c.Owners*min(day, c.SalesThrough+4) - missing
			sold := 4 * (c.Owners*min(day, c.SalesThrough) - missing)
			if w.Coins != w.Issued-w.Removed+15*c.Owners || w.Shifts != shifts || w.Produced != 4*shifts || w.Sold != sold || w.Revenue != 2*sold || w.Removed != max(0, shifts-3*c.Owners) && !c.Leave {
				t.Fatal(c, w)
			}
			if c.Leave {
				awayDays := day - missing
				if w.Removed != max(0, day-3)+max(0, awayDays-3) || w.Exits != 1 || w.Entries != 10+boolN(c.Return && day >= 30) {
					t.Fatal(c, w)
				}
				wantIdle := 0
				if day >= 30 && awayDays == 1 {
					wantIdle = 24
				}
				if w.IdleCoins != wantIdle {
					t.Fatal("idle", c, w)
				}
			} else if w.Entries != 10 || w.Exits != 0 || w.IdleCoins != 0 {
				t.Fatal(c, w)
			}
			if sold > 0 && (w.Median == nil || *w.Median != 2) {
				t.Fatal(c, w)
			}
			if shifts == 0 {
				if w.Median != nil || w.PerShift != nil || w.SoldShare != nil {
					t.Fatal(w)
				}
			} else if *w.PerShift != float64(2*sold)/float64(shifts) || *w.SoldShare != float64(sold)/float64(4*shifts) {
				t.Fatal(w)
			}
			if c.Name == "stop" && day > 7 {
				for _, b := range inv.Bakeries {
					if b.Bread != 16 || inv.listed(b.ID) != 16 {
						t.Fatal(b)
					}
				}
			}
			out.Windows = append(out.Windows, w)
		}
	}
	auditBusiness(t, m.journal, m.receipts)
	hash := sha256.New()
	enc := json.NewEncoder(hash)
	for i := range m.journal {
		if err := enc.Encode(m.journal[i]); err != nil {
			t.Fatal(err)
		}
		if err := enc.Encode(m.receipts[i]); err != nil {
			t.Fatal(err)
		}
	}
	if err := enc.Encode(m.pending); err != nil {
		t.Fatal(err)
	}
	out.Digest = fmt.Sprintf("%x", hash.Sum(nil))
	return out
}
func boolN(b bool) int {
	if b {
		return 1
	}
	return 0
}

func TestHorizon(t *testing.T) {
	raw, err := os.ReadFile("testdata/m4/cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []caseM4
	if json.Unmarshal(raw, &cases) != nil || len(cases) != 6 {
		t.Fatal("M4 cases")
	}
	for _, c := range cases {
		a, err := json.Marshal(horizon(t, c))
		if err != nil {
			t.Fatal(err)
		}
		b, err := json.Marshal(horizon(t, c))
		if err != nil || string(a) != string(b) {
			t.Fatal("replay", c, err)
		}
		t.Log(string(a))
	}
}

// A separate day after ten free openings. No rental fees or wages.
func TestHorizonGrain(t *testing.T) {
	m := beginM4(t, 0)
	at := time.Second
	for i := 0; i < 39; i++ {
		base := 10
		if i >= 24 {
			base = 30
		}
		for _, id := range people {
			submit(t, m, prepare(fmt.Sprintf("prep%d%s", i, id), id, at, m.version, base, 0, 0), "accepted")
			at++
		}
		at += time.Duration(base) * stepPeriod
		advanceTo(m, t, workAt(at-1))
	}
	for _, id := range people {
		submit(t, m, businessAt("free"+id, at, m.version, businessRequest{Profile: id, Open: quote("room", 0, 0, 0)}), "accepted")
		at++
	}
	warehouseDay(t, m, 1, time.Hour*2)
	at = 3 * time.Hour
	for _, id := range people {
		q := businessRequest{Profile: id, Bakery: "owned/free" + id, Deposit: amount(3)}
		submit(t, m, businessAt("deposit"+id, at, m.version, q), "accepted")
		at++
		q.Deposit = nil
		q.Purchase = &grainOrder{1, 1, 1}
		for i := 0; i < 3; i++ {
			submit(t, m, businessAt(fmt.Sprintf("grain%d%s", i, id), at, m.version, q), "accepted")
			at++
		}
	}
	w := observeM4(m, 1)
	if w.Issued != 60 || w.Removed != 30 || w.Coins != 30 || w.Fund != 0 {
		t.Fatal(w)
	}
	for _, b := range m.world.inventory.Bakeries {
		if b.Grain != 3 || b.Cash != 0 || m.world.inventory.Profiles[b.Owner].GrainRemaining != 0 {
			t.Fatal(b)
		}
	}
	auditBusiness(t, m.journal, m.receipts)
	t.Log("30 purchases", w)
}
