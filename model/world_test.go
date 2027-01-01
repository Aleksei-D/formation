package model

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"slices"
	"testing"
	"time"
)

func opening(ids ...string) command {
	r := request{Rules: "2.0-rc.8", World: "M4", Intent: "start", At: "2027-01-02T00:00:00Z",
		Applications: []application{}, Draw: []uint32{2, 0}}
	for _, id := range ids {
		r.Applications = append(r.Applications, application{id, "2027-01-01T12:00:00Z"})
	}
	return command{Open: &r}
}

func send(t *testing.T, w *world, c command) result {
	t.Helper()
	r := w.apply(c)
	if r.Error != "" {
		t.Fatal(c, r.Error)
	}
	return r
}

func encode(t *testing.T, x any) string {
	t.Helper()
	b, err := json.Marshal(x)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// AC-01, AC-04, AC-08. Expected facts independent of the draw and of accounting totals.
func TestLedger(t *testing.T) {
	for _, tc := range []struct {
		people, winners []string
		coins, grain    int
	}{
		{[]string{}, []string{}, 0, 0},
		{[]string{"A"}, []string{"A"}, 15, 3},
		{[]string{"B", "A"}, []string{"A", "B"}, 30, 6},
		{[]string{"C", "B", "A", "A"}, []string{"C", "A"}, 30, 6},
	} {
		t.Run(fmt.Sprint(tc.people), func(t *testing.T) {
			var w world
			r := send(t, &w, opening(tc.people...))
			inv := r.Inventory
			n := len(tc.winners)
			if !reflect.DeepEqual(r.Receipt.Winners, tc.winners) || len(r.Receipt.Grants) != n || len(inv.Bakeries) != n ||
				inv.Sources != (sources{OpeningCoins: tc.coins, OpeningGrain: tc.grain}) || inv.Fund != 0 || inv.Reserved != 0 || inv.Bookings != 0 || inv.ShiftObligations != 0 {
				t.Fatal(encode(t, r))
			}
			for i, id := range tc.winners {
				b := inv.Bakeries[i]
				if b.ID != fmt.Sprintf("bakery-%d", i+1) || b != (bakery{ID: b.ID, Owner: id, WagesOnly: 15, Grain: 3}) || r.Receipt.Grants[i] != (grant{Profile: id, Bakery: b.ID, WagesOnly: 15, Grain: 3}) {
					t.Fatal(b, r.Receipt.Grants)
				}
			}
			unique := slices.Clone(tc.people)
			slices.Sort(unique)
			unique = slices.Compact(unique)
			if len(inv.Profiles) != len(unique) {
				t.Fatal(inv.Profiles)
			}
			for _, id := range unique {
				want := profile{Role: "worker", Items: [4]string{"table", "bed", "frame", "book"}, GrainRemaining: 3, WarehouseRemaining: 6}
				if i := slices.Index(tc.winners, id); i >= 0 {
					want.Role = "owner"
					want.Business = inv.Bakeries[i].ID
					want.PreparationUsed = true
				}
				if inv.Profiles[id] != want {
					t.Fatal(id, inv.Profiles[id], want)
				}
			}
		})
	}
}

// AC-02. Enumerate independent residues for both picks, including non-sorted input.
func TestLottery(t *testing.T) {
	for _, ids := range [][]string{{"A", "B", "C"}, {"C", "A", "B", "A"}, {"B", "B", "C", "A"}} {
		counts := map[string]int{}
		for first := uint32(0); first < 3; first++ {
			for second := uint32(0); second < 2; second++ {
				c := opening(ids...)
				c.Open.Draw = []uint32{first, second}
				r := send(t, &world{}, c)
				pair := r.Receipt.Winners
				if len(pair) != 2 || pair[0] != string("ABC"[first]) || pair[0] == pair[1] {
					t.Fatal(pair)
				}
				counts[pair[0]+pair[1]]++
				again := send(t, &world{}, c)
				if encode(t, r) != encode(t, again) {
					t.Fatal("unstable draw")
				}
			}
		}
		for _, pair := range []string{"AB", "AC", "BA", "BC", "CA", "CB"} {
			if counts[pair] != 1 {
				t.Fatal(counts)
			}
		}
	}
	// With four candidates, the second pick has a rejection tail, too.
	c := opening("D", "B", "A", "C")
	c.Open.Draw = []uint32{3, 4294967295, 2}
	if got := send(t, &world{}, c).Receipt.Winners; !slices.Equal(got, []string{"D", "C"}) {
		t.Fatal(got)
	}
}

// AC-06
func TestWindow(t *testing.T) {
	for _, at := range []string{"2027-01-02T00:00:00Z", "2027-01-01T23:59:59Z", "2027-01-02T00:00:01.123Z"} {
		start, err := time.Parse(time.RFC3339Nano, at)
		if err != nil {
			t.Fatal(err)
		}
		c := opening()
		c.Open.At = at
		for i, offset := range []time.Duration{-24*time.Hour - time.Second, -24 * time.Hour, -time.Second, 0, time.Second} {
			c.Open.Applications = append(c.Open.Applications, application{string("ABCDE"[i]), start.Add(offset).Format(time.RFC3339Nano)})
		}
		c.Open.Applications = append(c.Open.Applications, application{"B", at}, application{"C", c.Open.Applications[0].At})
		r := send(t, &world{}, c)
		if !slices.Equal(r.Receipt.Winners, []string{"B", "C"}) || len(r.Inventory.Profiles) != 2 {
			t.Fatal(at, r)
		}
	}
}

// AC-03, AC-07
func TestLedgerReplay(t *testing.T) {
	for _, ids := range [][]string{nil, {"A"}, {"A", "B"}, {"A", "B", "C"}} {
		var w world
		c := opening(ids...)
		start := send(t, &w, c)
		original := encode(t, start)
		if encode(t, send(t, &w, c)) != original {
			t.Fatal("second start")
		}
		if len(ids) > 0 {
			id := start.Receipt.Winners[0]
			gone := send(t, &w, command{Leave: id})
			if !gone.Inventory.Profiles[id].Away || gone.Inventory.Profiles[id].Role != "owner" || gone.Inventory.Bakeries[0].Owner != id {
				t.Fatal(gone)
			}
			back := send(t, &w, command{Join: id})
			if encode(t, back.Inventory) != encode(t, start.Inventory) {
				t.Fatal("return changed inventory")
			}
			send(t, &w, command{Leave: id})
		}
		late := send(t, &w, command{Join: "late"})
		if p := late.Inventory.Profiles["late"]; p.Role != "worker" || p.Business != "" || p.PreparationUsed || p.Wallet != 0 {
			t.Fatal(p)
		}
		if encode(t, start) != original {
			t.Fatal("historical inventory changed")
		}
		current := encode(t, late.Inventory)
		for _, change := range []func(*request){
			func(r *request) { r.Draw = []uint32{1, 0} },
			func(r *request) { r.Applications = append(r.Applications, application{"late", "2027-01-01T12:00:00Z"}) },
			func(r *request) { r.Intent = "other" },
			func(r *request) { r.World = "other" },
		} {
			altered := opening(ids...)
			change(altered.Open)
			refused := w.apply(altered)
			if refused.Error == "" || encode(t, refused.Inventory) != current {
				t.Fatal("expected unchanged refusal", refused)
			}
		}
		again := send(t, &w, c)
		if encode(t, again.Receipt) != encode(t, start.Receipt) || encode(t, again.Inventory) != current || encode(t, again.Inventory.Bakeries) != encode(t, start.Inventory.Bakeries) {
			t.Fatal(again)
		}
	}
}

func TestInvalidOpening(t *testing.T) {
	for _, change := range []func(*request){
		func(r *request) { r.Draw = []uint32{4294967295, 1} },
		func(r *request) { r.Rules = "2.0-rc.7" },
		func(r *request) { r.At = "tomorrow" },
		func(r *request) { r.Applications[0].At = "2027-01-01T12:00:00+03:00" },
		func(r *request) { r.Applications[0].Profile = "  " },
		func(r *request) { r.World = "" },
		func(r *request) { r.Intent = "" },
	} {
		var w world
		c := opening("A", "B", "C")
		change(c.Open)
		if r := w.apply(c); r.Error == "" || r.Receipt != nil {
			t.Fatal(r)
		}
		corrected := opening("A")
		corrected.Open.Intent = "new"
		if r := send(t, &w, corrected); r.Inventory.Sources.OpeningCoins != 15 {
			t.Fatal(r)
		}
	}
}

// AC-05. Exercise the public JSON boundary in separate sessions.
func TestReplay(t *testing.T) {
	input, err := os.ReadFile("testdata/start.json")
	if err != nil {
		t.Fatal(err)
	}
	var a, b bytes.Buffer
	for _, out := range []*bytes.Buffer{&a, &b} {
		if err := Run(bytes.NewReader(input), out); err != nil {
			t.Fatal(err)
		}
	}
	if !bytes.Equal(a.Bytes(), b.Bytes()) {
		t.Fatal("different runs")
	}
	var r result
	if err := json.Unmarshal(a.Bytes(), &r); err != nil {
		t.Fatal(err)
	}
	if r.Error != "" || r.Version == "" || r.Summary == "" || r.Receipt == nil || r.Receipt.Algorithm == "" || r.Receipt.ID == "" ||
		!slices.Equal(r.Receipt.Winners, []string{"C", "A"}) || len(r.Inventory.Profiles) != 3 || r.Inventory.Sources.OpeningCoins != 30 || r.Inventory.Sources.OpeningGrain != 6 {
		t.Fatal(a.String())
	}
	var c command
	if err := json.Unmarshal(input, &c); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(*c.Open, r.Receipt.Input) {
		t.Fatal("incomplete receipt")
	}
}
