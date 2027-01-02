package model

import (
	"reflect"
	"testing"
	"time"
)

// Rebuild the M1 accounts from movements, without consulting the model's
// stock selector, price calculation or timer functions.
type foodAccount struct {
	wallet, free, eaten, spent, credit, experience int
	stock                                          []loaf
	remaining                                      []half
}

func auditFood(t *testing.T, rows []entry, receipts []outcome) {
	t.Helper()
	accounts := map[string]*foodAccount{"A": {}, "B": {}}
	produced, issued, withdrawn, reserved, ri := 0, 0, 0, 0, 0
	var version uint64
	for i, r := range rows {
		inv := r.Inventory
		fail := func(reason string) { t.Fatalf("row %d %s: %s", i+1, r.ID, reason) }
		if r.Position != i+1 || r.Before != version {
			fail("sequence")
		}
		if r.Original == 0 {
			if ri >= len(receipts) {
				fail("missing receipt")
			}
			x := receipts[ri]
			ri++
			if x.ID != r.Intent || x.Position != r.Position || x.State != r.After || x.Status != r.Status || x.Error != r.Error || !reflect.DeepEqual(x.Food, r.Changes.Food) || !reflect.DeepEqual(x.Work, r.Changes.Work) || !reflect.DeepEqual(x.Trial, r.Changes.Trial) {
				fail("receipt")
			}
		} else if r.Original > i || rows[r.Original-1].Intent != r.Intent {
			fail("original")
		}
		if r.Status != "accepted" || r.Original != 0 {
			if !reflect.DeepEqual(r.Changes, changes{}) || !reflect.DeepEqual(inv, rows[i-1].Inventory) {
				fail("refusal or replay")
			}
		} else {
			version++
		}
		if r.After != version {
			fail("version")
		}
		if w := r.Changes.Work; w != nil {
			if w.Source == "emission" {
				issued++
			}
			reserved += w.Reserved
			accounts[w.Profile].wallet += w.Paid
		}
		if c := r.Changes.Trial; c != nil {
			a := accounts[c.Profile]
			withdrawn += c.Grain + c.Oven
			a.wallet += c.Payment - c.Grain - c.Oven
			a.free += c.Free
			produced += c.Produced
			if c.Produced > 0 {
				a.credit++
				a.experience++
			}
			if c.Delivered > 0 {
				b := accounts[c.Recipient]
				b.wallet -= c.Payment
				for n := 1; n <= c.Delivered; n++ {
					b.stock = append(b.stock, loaf{r.Intent, n})
				}
			}
		}
		if c := r.Changes.Food; c != nil {
			a := accounts[c.Profile]
			for _, l := range c.Opened {
				if len(a.stock) == 0 || l != a.stock[0] {
					fail("delivery")
				}
				a.stock = a.stock[1:]
				a.eaten++
				a.remaining = append(a.remaining, half{l, 1}, half{l, 2})
			}
			for _, h := range c.Used {
				if len(a.remaining) == 0 || h != a.remaining[0] {
					fail("half")
				}
				a.remaining = a.remaining[1:]
				a.spent++
			}
			if len(c.Used) > 0 && (r.Kind != "prepare" || len(c.Used) != c.Work.Fast) || len(c.Opened) > 0 && r.Kind != "eat" && r.Kind != "prepare" {
				fail("implicit spending")
			}
			if j := c.Work; j != nil {
				done := j.FastSteps + j.NormalSteps
				if done != j.Touches+j.Automatic || j.FastSteps > 5*j.Fast || j.NormalSteps > 0 && j.FastSteps != 5*j.Fast {
					fail("progress")
				}
				if done == j.Base-5*j.Fast {
					if c.Credit != 1 || j.Next != "" || inv.Profiles[c.Profile].Food.Active != nil {
						fail("completion")
					}
					a.credit++
				} else if j.Next == "" || c.Credit != 0 || !reflect.DeepEqual(j, inv.Profiles[c.Profile].Food.Active) {
					fail("ongoing")
				}
			}
			if c.Price != 39-a.credit || c.Remaining != len(a.remaining) {
				fail("price or remainder")
			}
			prior := rows[i-1].Inventory.Profiles[c.Profile]
			p := inv.Profiles[c.Profile]
			p.Food, p.Bread, p.Buyout, p.Satiety = prior.Food, prior.Bread, prior.Buyout, prior.Satiety
			if !reflect.DeepEqual(prior, p) {
				fail("unrelated profile change")
			}
		}
		coins, bread := inv.Fund+inv.Reserved, 0
		for id, p := range inv.Profiles {
			a := accounts[id]
			coins += p.Wallet
			bread += p.Bread + a.eaten
			if p.Trial != nil {
				if p.Trial.Free != a.free || p.GrainRemaining+len(p.Trial.Releases) != 3 {
					fail("free or quota")
				}
				bread += p.Trial.Free
				for _, l := range p.Trial.Lots {
					bread += l.Quantity
				}
			}
			if p.Warehouse != nil && p.WarehouseRemaining+len(p.Warehouse.Releases) != 6 {
				fail("warehouse quota")
			}
			if p.Bread != len(a.stock) || p.Wallet != a.wallet || p.Experience != a.experience || p.Buyout != a.credit || p.Satiety != len(a.remaining) || p.Satiety+a.spent != 2*a.eaten || p.Satiety > 2 {
				fail("profile " + id)
			}
			if f := p.Food; f != nil {
				if f.Spent != a.spent || f.Eaten != a.eaten || (f.Open != nil) != (p.Satiety > 0) || f.Open != nil && *f.Open != a.remaining[0].Loaf {
					fail("satiety source")
				}
			} else if a.eaten > 0 {
				fail("missing consumption")
			}
		}
		if bread != produced || coins != issued-withdrawn || inv.Sources.WarehouseCoins != issued || inv.Sources.Withdrawals != withdrawn || inv.Reserved != reserved || inv.Fund != 0 || len(inv.Bakeries) != 0 || inv.Bookings != 0 || inv.ShiftObligations != 0 {
			fail("M1 inventory")
		}
	}
	if ri != len(receipts) {
		t.Fatal("extra receipt", ri)
	}
}

func TestFoodAC08Audit(t *testing.T) {
	for name, state := range map[string]uint64{"m1": 191, "mixed": 204, "long": 459} {
		t.Run(name, func(t *testing.T) {
			r := foodRun(t, name)
			auditFood(t, r.Journal, r.Receipts)
			if r.State != state || len(r.Queue) != 13 || !reflect.DeepEqual(r.Inventory, r.Journal[len(r.Journal)-1].Inventory) {
				t.Fatal(r.State)
			}
			if !reflect.DeepEqual(r, runDocument(t, []byte(encode(t, r.Input)))) {
				t.Fatal("replay")
			}
			if name == "m1" {
				a, b := r.Inventory.Profiles["A"], r.Inventory.Profiles["B"]
				if a.Wallet != 6 || b.Wallet != 4 || a.Buyout != 1 || b.Buyout != 2 || b.Food.Elapsed != 20*time.Second || b.Food.Eaten != 1 || b.Food.Spent != 2 || a.Trial.Lots["lot1"] != (lot{2, 3, 2}) || len(r.Journal) != 195 || len(r.Receipts) != 193 {
					t.Fatal(r.Summary)
				}
			}
		})
	}
}
