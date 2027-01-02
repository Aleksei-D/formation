package model

import (
	"os"
	"reflect"
	"testing"
)

func TestFund(t *testing.T) {
	data, err := os.ReadFile("testdata/fund-m19.json")
	if err != nil {
		t.Fatal(err)
	}
	for _, swapped := range []bool{false, true} {
		for _, stale := range []bool{false, true} {
			in := runDocument(t, data).Input
			n := len(in.Actions) - 5
			tail := in.Actions[n:]
			first, second := tail[0].Register, tail[1].Register
			if swapped {
				for i := 0; i < 4; i += 2 {
					a, b := tail[i].Register, tail[i+1].Register
					a.Start, b.Start = b.Start, a.Start
				}
			}
			if stale {
				retry := *second
				retry.ID, retry.Intent = "confirmed", "confirmed"
				second.Expected = first.Expected
				tail[3].Register.Expected = first.Expected
				in.Actions = append(in.Actions[:n+2:n+2], action{Register: &retry})
				in.Actions = append(in.Actions, tail[2:]...)
			}
			r := runDocument(t, []byte(encode(t, in)))
			auditBusiness(t, r.Journal, r.Receipts)
			if !reflect.DeepEqual(r, runDocument(t, []byte(encode(t, r.Input)))) {
				t.Fatal("replay")
			}
			byID := map[string]entry{}
			for _, row := range r.Journal {
				byID[row.ID] = row
			}
			a, b := byID["first"], byID["second"]
			if stale {
				if b.Status != "rejected" || b.Error != "ожидаемая версия не совпадает с текущей" || byID["secondAgain"].Status != "rejected" {
					t.Fatal(b)
				}
				b = byID["confirmed"]
			}
			before := r.Journal[a.Position-2].Inventory
			if before.Fund != 1 || before.Reserved != 0 || a.Changes.Work.Source != "fund" || a.At != b.At || b.Changes.Work.Source != "emission" || b.Inventory.Fund != 0 || b.Inventory.Reserved != 2 {
				t.Fatal("sources")
			}
			if r.Inventory.Reserved != 0 || r.Inventory.Sources.WarehouseCoins != before.Sources.WarehouseCoins+1 || r.State != b.After+20 {
				t.Fatal(r.Summary)
			}
			for _, id := range []string{"B", "C"} {
				p := r.Inventory.Profiles[id]
				if p.Wallet != 1 || p.WarehouseRemaining != 5 || len(p.Warehouse.Releases) != 1 || p.Warehouse.Active != nil {
					t.Fatal(p)
				}
			}
			for _, id := range []string{"first", "second"} {
				if byID[id+"Again"].Original != byID[id].Position {
					t.Fatal(id)
				}
			}
		}
	}
}
