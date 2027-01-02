package model

import (
	"fmt"
	"reflect"
	"testing"
	"time"
)

// Rebuild balances from movements and compare every historical snapshot.
func auditTrial(t *testing.T, r scenarioResult) {
	t.Helper()
	coins, home, free, grain, sales, exp := map[string]int{}, map[string]int{}, map[string]int{}, map[string]int{}, map[string]int{}, map[string]int{}
	lots := map[string]lot{}
	var prev inventory
	var version uint64
	bought, produced, rc := 0, 0, 0
	for i, row := range r.Journal {
		fail := func(what string) { t.Fatalf("row %d (%s): %s", i+1, row.ID, what) }
		inv := row.Inventory
		if row.Position != i+1 || row.Before != version {
			fail("position/version")
		}
		if row.Original == 0 {
			o := r.Receipts[rc]
			rc++
			if o.Position != i+1 || o.State != row.After || o.ID != row.Intent || o.Status != row.Status || o.Error != row.Error || !reflect.DeepEqual(o.Trial, row.Changes.Trial) || !reflect.DeepEqual(o.Work, row.Changes.Work) {
				fail("receipt")
			}
		} else if orig := r.Journal[row.Original-1]; orig.Intent != row.Intent || orig.Original != 0 || row.Status != "conflict" && (orig.Status != row.Status || orig.Error != row.Error) {
			fail("repeat")
		}
		if row.Original != 0 || row.Status != "accepted" {
			if !reflect.DeepEqual(prev, inv) || !reflect.DeepEqual(row.Changes, changes{}) {
				fail("movement on refusal or replay")
			}
		} else {
			version++
		}
		if row.After != version {
			fail("state")
		}
		if w := row.Changes.Work; w != nil {
			coins[w.Profile] += w.Paid
		}
		if c := row.Changes.Trial; c != nil {
			id := c.Profile
			coins[id] += c.Payment - c.Oven - c.Grain
			sales[id] += c.Payment
			if c.Recipient != "" {
				coins[c.Recipient] -= c.Payment
				home[c.Recipient] += c.Delivered
			}
			free[id] += c.Free
			grain[id] += c.Reserved
			bought += c.Grain
			produced += c.Produced
			if c.Produced != 0 {
				exp[id]++
			}
			if c.Offer != nil {
				if c.Offer.Version != lots[c.Lot].Version+1 {
					fail("lot version")
				}
				lots[c.Lot] = *c.Offer
			}
		}
		money, bread, reserved, activeLots := inv.Fund+inv.Reserved, 0, 0, 0
		for id, p := range inv.Profiles {
			if p.Wallet != coins[id] || p.Wallet < 0 || p.Bread != home[id] || p.Bread < 0 || p.Experience != exp[id] || p.Buyout != min(39, exp[id]) || p.Satiety != 0 || p.Business != "" {
				fail("profile " + id)
			}
			money += p.Wallet
			bread += p.Bread
			if s := p.Trial; s != nil {
				if p.GrainRemaining != 3-len(s.Releases) || p.GrainRemaining < 0 || s.Revenue != sales[id] || s.Free != free[id] || s.Free < 0 {
					fail("trial " + id)
				}
				bread += s.Free
				if s.Active != nil {
					if s.Active.Grain != 1 || grain[id] != 1 || s.Free != 0 || len(s.Lots) != 0 || (p.Warehouse != nil && p.Warehouse.Active != nil) {
						fail("reservation")
					}
					reserved++
				} else if grain[id] != 0 {
					fail("spent grain")
				}
				for name, l := range s.Lots {
					if l != lots[name] || l.Quantity <= 0 {
						fail("stock " + name)
					}
					activeLots++
					bread += l.Quantity
				}
			}
		}
		for _, l := range lots {
			if l.Quantity > 0 {
				activeLots--
			}
		}
		if activeLots != 0 || inv.Bookings != 0 || inv.ShiftObligations != 0 || len(inv.Bakeries) != 0 || inv.Fund != 0 || inv.Sources.OpeningGrain != 0 || inv.Sources.OpeningCoins != 0 ||
			money != inv.Sources.WarehouseCoins-inv.Sources.Withdrawals || inv.Sources.Withdrawals != 2*bought || produced != bread || bought*4 != reserved*4+produced {
			fail("conservation")
		}
		prev = inv
	}
	if rc != len(r.Receipts) || version != r.State || !reflect.DeepEqual(prev, r.Inventory) {
		t.Fatal("final inventory")
	}
}

func TestTrialAC08Replay(t *testing.T) {
	base := warehouseRun(t, "m1")
	for _, name := range []string{"m1", "unsold", "quota"} {
		t.Run(name, func(t *testing.T) {
			r := trialRun(t, name)
			if !reflect.DeepEqual(r.Input.Actions[:len(base.Input.Actions)], base.Input.Actions) || !reflect.DeepEqual(r.Journal[:len(base.Journal)], base.Journal) {
				t.Fatal("changed M1 prefix")
			}
			auditTrial(t, r)
			again := runDocument(t, []byte(encode(t, r.Input)))
			if !reflect.DeepEqual(again, r) {
				t.Fatal("input replay")
			}
		})
	}
}

func TestTrialAC08OrderAndHistory(t *testing.T) {
	for _, reverse := range []bool{false, true} {
		m := baked(t)
		listing := trialEvent("lot", ready+1, 176, publish(4, 2))
		home := trialEvent("home", ready+1, 176, trialOps{Home: &portion{"A", "batch", 4}})
		first, second := listing, home
		if reverse {
			first, second = second, first
		}
		deliver(m, t, first, second)
		advanceTo(m, t, first.At)
		if last(m).Status != "rejected" || last(m).ID != second.ID || m.version != 177 {
			t.Fatal(last(m))
		}
		size := len(m.journal)
		history := encode(t, m.journal)
		advanceTo(m, t, workAt(ready+48*time.Hour))
		for i, e := range []event{first, second} {
			e.At, e.ID = workAt(ready+48*time.Hour+time.Duration(i+1)), e.ID+"-retry"
			row := submit(t, m, e, []string{"accepted", "rejected"}[i])
			if row.Original == 0 || row.Before != row.After || row.Changes.Trial != nil {
				t.Fatal(row)
			}
		}
		if history != encode(t, m.journal[:size]) {
			t.Fatal("historical journal changed")
		}
	}
}

func TestTrialBuyoutLimit(t *testing.T) {
	m := warehouseClock(t)
	advanceTo(m, t, midnight)
	for day := 1; day <= 40; day++ {
		at := time.Duration(day) * 25 * time.Hour
		advanceTo(m, t, workAt(at))
		for i := 1; i <= 2; i++ {
			start := at + time.Duration(i)*(time.Minute+1)
			submit(t, m, startOrder(fmt.Sprintf("w%d-%d", day, i), "A", start, m.version), "accepted")
			advanceTo(m, t, workAt(start+time.Minute))
		}
		id := fmt.Sprint(day)
		submit(t, m, rental(id, at+4*time.Minute, m.version), "accepted")
		advanceTo(m, t, workAt(at+8*time.Minute))
		submit(t, m, trialEvent("home"+id, at+9*time.Minute, m.version, trialOps{Home: &portion{"A", id, 4}}), "accepted")
	}
	if a := m.world.inventory.Profiles["A"]; a.Buyout != 39 || a.Experience != 40 || a.Bread != 160 || a.Wallet != 0 {
		t.Fatal(a)
	}
}

func TestTrialAC08RepeatAndConflict(t *testing.T) {
	m := funded(t)
	actions := []event{
		rental("batch", trialT, 135),
		trialEvent("lot", ready, 176, publish(4, 2)),
		trialEvent("sale", ready+1, 177, purchaseOf(1, 1, 2)),
		trialEvent("remove", ready+2, 178, trialOps{Unlist: &lotRef{"A", "lot", 2}}),
		trialEvent("home", ready+3, 179, trialOps{Home: &portion{"A", "batch", 3}}),
	}
	deliver(m, t, actions...)
	advanceTo(m, t, workAt(ready+4))
	if m.version != 180 {
		t.Fatal(last(m))
	}
	for i, e := range actions {
		e.ID, e.At = e.ID+"-changed", workAt(ready+time.Duration(10+2*i))
		expected := e.Expected
		current := m.version
		e.Expected = &current
		submit(t, m, e, "conflict")
		e.ID, e.At, e.Expected = e.ID+"-repeat", workAt(ready+time.Duration(11+2*i)), expected
		if r := submit(t, m, e, "accepted"); r.Original == 0 || r.After != 180 {
			t.Fatal(r)
		}
	}
	auditTrial(t, scenarioResult{State: m.version, Inventory: m.world.inventory, Journal: m.journal, Receipts: m.receipts})
}
