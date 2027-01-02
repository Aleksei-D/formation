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

const trialT = 24*time.Hour + 5*time.Minute + time.Nanosecond

func trialEvent(id string, at time.Duration, v uint64, o trialOps) event {
	return event{ID: id, At: workAt(at), Operation: Operation{Intent: id, Expected: &v, trialOps: o}}
}
func rental(id string, at time.Duration, v uint64) event {
	a := "A"
	return trialEvent(id, at, v, trialOps{Rent: &a})
}

// Replay the entire FM-003 input, including the two refusals.
func funded(t *testing.T) *timeline {
	input := warehouseRun(t, "m1").Input
	m := clock(t, input.Initial)
	m.warehouse = true
	for _, a := range input.Actions {
		if a.Register != nil {
			deliver(m, t, *a.Register)
		} else {
			advanceTo(m, t, *a.Advance)
		}
	}
	if m.version != 135 {
		t.Fatal(m.version)
	}
	return m
}

func last(m *timeline) entry { return m.journal[len(m.journal)-1] }

func submit(t *testing.T, m *timeline, e event, want string) entry {
	t.Helper()
	deliver(m, t, e)
	advanceTo(m, t, e.At)
	row := last(m)
	if row.ID != e.ID || row.Status != want {
		t.Fatal(e.ID, want, row)
	}
	return row
}

// Use a new nanosecond with no intervening deadlines.
func refuse(t *testing.T, m *timeline, e event, reason string) {
	t.Helper()
	before, queue := encode(t, m.world.inventory), encode(t, m.pending)
	row := submit(t, m, e, "rejected")
	if row.Before != row.After || !strings.Contains(row.Error, reason) || before != encode(t, m.world.inventory) || queue != encode(t, m.pending) || !reflect.DeepEqual(row.Changes, changes{}) {
		t.Fatal(row)
	}
}

func TestTrialAC01Rent(t *testing.T) {
	m := funded(t)
	e := rental("oven", trialT, 135)
	row := submit(t, m, e, "accepted")
	v := row.Inventory
	p := v.Profiles["A"]
	c := row.Changes.Trial
	if row.After != 136 || c.Oven != 1 || c.Grain != 1 || c.Reserved != 1 || p.Wallet != 4 || v.Profiles["B"].Wallet != 6 || v.Fund != 0 || v.Sources != (sources{WarehouseCoins: 12, Withdrawals: 2}) ||
		p.GrainRemaining != 2 || p.Trial.Active.Grain != 1 || p.Trial.Active.Job != "oven" || p.Trial.Free != 0 || p.Experience != 0 || p.Buyout != 0 || p.Bread != 0 || len(m.pending) != 14 {
		t.Fatal(row)
	}
	e.ID, e.At = "retry", workAt(trialT+1)
	if r := submit(t, m, e, "accepted"); r.Original != row.Position || r.After != 136 || len(m.pending) != 14 {
		t.Fatal(r)
	}
}

func earn(t *testing.T, n int, owners ...string) *timeline {
	m := warehouseClock(t, owners...)
	for i := 0; i < n; i++ {
		deliver(m, t, startOrder(fmt.Sprintf("w%d", i), "A", time.Duration(i)*time.Minute, uint64(2+11*i)))
	}
	advanceTo(m, t, workAt(time.Duration(n)*time.Minute))
	if m.world.inventory.Profiles["A"].Wallet != n {
		t.Fatal(m.version)
	}
	return m
}
func TestTrialAC02Refusals(t *testing.T) {
	m := clock(t, beforeT)
	m.warehouse = true
	deliver(m, t, deadline("open", midnight, "A"))
	advanceTo(m, t, midnight)
	refuse(t, m, rental("no-entry", 1, 1), "вход")
	refuse(t, earn(t, 1), rental("short", time.Minute+1, 13), "не хватает")
	const at = 3*time.Minute + 1
	refuse(t, earn(t, 3, "A"), rental("owner", at, 35), "рабочего")
	m = earn(t, 3)
	submit(t, m, startOrder("four", "A", at, 35), "accepted")
	refuse(t, m, rental("busy", at+1, 36), "занят")
	m = earn(t, 3)
	refuse(t, m, rental("stale", at, 34), "версия")
	submit(t, m, rental("oven", at+1, 35), "accepted")
	refuse(t, m, startOrder("four", "A", at+2, 36), "занят")
	refuse(t, m, rental("twice", at+3, 36), "занят")
	advanceTo(m, t, workAt(at+1+4*time.Minute))
	refuse(t, m, rental("left", at+2+4*time.Minute, 76), "партия")
}

const ready = trialT + 4*time.Minute

func TestTrialAC03Timer(t *testing.T) {
	for _, away := range []bool{false, true} {
		m := funded(t)
		submit(t, m, rental("oven", trialT, 135), "accepted")
		want := uint64(176)
		if away {
			a := "A"
			leave := arrival("exit", workAt(trialT+1), a, 136)
			leave.Join, leave.Leave = nil, &a
			submit(t, m, leave, "accepted")
			refuse(t, m, tap("offline", a, "oven", 1, trialT+2, 137), "вход")
			want++
		}
		advanceTo(m, t, workAt(ready-1))
		p := m.world.inventory.Profiles["A"]
		final := m.pending[0]
		if p.Trial.Active.Progress != 39 || p.Trial.Active.Grain != 1 || p.Experience != 0 || p.Trial.Free != 0 || m.version != want-1 {
			t.Fatal(p)
		}
		deliver(m, t, tap("late", "A", "oven", 1, ready, want))
		advanceTo(m, t, workAt(ready))
		p = m.world.inventory.Profiles["A"]
		if m.version != want || last(m).Status != "rejected" || last(m).Before != want || p.Trial.Active != nil || p.Trial.Free != 4 || p.Buyout != 1 || p.Experience != 1 || p.Wallet != 4 || p.Away != away {
			t.Fatal(last(m))
		}
		pos := len(m.journal)
		m.executeDeadline(final)
		if len(m.journal) != pos || m.version != want {
			t.Fatal("duplicate deadline")
		}
		if away {
			submit(t, m, arrival("back", workAt(ready+1), "A", want), "accepted")
			if !reflect.DeepEqual(m.world.inventory.Profiles["A"].Trial, p.Trial) {
				t.Fatal("lost batch")
			}
		}
	}
}

func TestTrialAC03Touches(t *testing.T) {
	m := funded(t)
	submit(t, m, rental("job", trialT, 135), "accepted")
	queued := m.pending[0]
	for i := 1; i <= 40; i++ {
		id := fmt.Sprintf("tap%d", i)
		submit(t, m, tap(id, "A", "job", i, trialT+time.Duration(i), m.version), "accepted")
	}
	if m.version != 176 || m.world.inventory.Profiles["A"].Trial.Free != 4 || len(m.pending) != 13 {
		t.Fatal(last(m))
	}
	submit(t, m, trialEvent("home", trialT+41, 176, trialOps{Home: &portion{"A", "job", 4}}), "accepted")
	submit(t, m, rental("new", trialT+42, 177), "accepted")
	advanceTo(m, t, queued.Deadline.At)
	m.executeDeadline(queued)
	if m.version != 178 || m.world.inventory.Profiles["A"].Trial.Active.Progress != 0 {
		t.Fatal(last(m))
	}
	m = funded(t)
	submit(t, m, rental("job", trialT, 135), "accepted")
	first := tap("tap", "A", "job", 1, trialT+1, 136)
	row := submit(t, m, first, "accepted")
	refuse(t, m, tap("gap", "A", "job", 3, trialT+2, 137), "касание")
	refuse(t, m, tap("dupe", "A", "job", 1, trialT+3, 137), "касание")
	refuse(t, m, tap("foreign", "B", "job", 2, trialT+4, 137), "работы")
	for i := 2; i <= 6; i++ {
		deliver(m, t, tap(fmt.Sprint(i), "A", "job", i, trialT+time.Second, 135+uint64(i)))
	}
	first.ID, first.At = "replay", workAt(trialT+10*time.Second)
	repeat := submit(t, m, first, "accepted")
	job := repeat.Inventory.Profiles["A"].Trial.Active
	if repeat.Original != row.Position || job.Progress != 7 || job.Touches != 6 || job.Next != workAt(trialT+12*time.Second) || m.version != 143 {
		t.Fatal(job)
	}
}
func trialRun(t *testing.T, name string) scenarioResult {
	t.Helper()
	raw, err := os.ReadFile("testdata/trial-" + name + ".json")
	if err != nil {
		t.Fatal(err)
	}
	r := runDocument(t, raw)
	for _, a := range r.Actions {
		if a.Error != "" {
			t.Fatal(a)
		}
	}
	return r
}

func TestTrialInput(t *testing.T) {
	raw, err := os.ReadFile("testdata/trial-m1.json")
	if err != nil {
		t.Fatal(err)
	}
	for _, invalid := range []string{
		strings.ReplaceAll(string(raw), trialVersion, warehouseVersion),
		strings.ReplaceAll(string(raw), trialVersion, scenarioVersion),
		strings.ReplaceAll(string(raw), `"price":2`, `"price":1.9`),
		strings.ReplaceAll(string(raw), `"quantity":4`, `"quantity":0.5`),
		strings.ReplaceAll(string(raw), `"rent":"A"`, `"rent":"A","wallet":6`),
	} {
		var buf bytes.Buffer
		if RunScenario(strings.NewReader(invalid), &buf) == nil || buf.Len() != 0 {
			t.Fatal("invalid input accepted")
		}
	}
	m := funded(t)
	for i := 0; i < 3; i++ {
		e := rental("bad", trialT, 135)
		switch i {
		case 0:
			e.Expected = nil
		case 1:
			e.Join = e.Rent
		case 2:
			e.Home = &portion{"A", "bad", 1}
		}
		if _, err := m.register(e); err == nil {
			t.Fatal(e)
		}
	}
}

func baked(t *testing.T) *timeline {
	m := funded(t)
	submit(t, m, rental("batch", trialT, 135), "accepted")
	advanceTo(m, t, workAt(ready))
	return m
}

func publish(q, price int) trialOps { return trialOps{List: &listing{portion{"A", "batch", q}, price}} }
func purchaseOf(version uint64, q, price int) trialOps {
	return trialOps{Buy: &purchase{lotRef{"B", "lot", version}, "A", price, q}}
}

func TestTrialAC04NoDemand(t *testing.T) {
	r := trialRun(t, "unsold")
	a := r.Inventory.Profiles["A"]
	if a.Trial.Free != 0 || a.Trial.Lots["lot1"] != (lot{1, 4, 2}) || a.Trial.Revenue != 0 || a.Wallet != 4 || r.Inventory.Profiles["B"].Wallet != 6 || a.Experience != 1 || a.Buyout != 1 || r.State != 190 || len(r.Queue) != 0 ||
		!strings.Contains(r.Summary, "возможная выручка 8") || !strings.Contains(r.Summary, "фактическая выручка 0") {
		t.Fatal(a, r.Summary)
	}
	for _, row := range r.Journal {
		if row.After == 176 {
			s := row.Inventory.Profiles["A"].Trial
			if s.Free != 4 || len(s.Lots) != 0 {
				t.Fatal(row)
			}
		}
		if (row.ID == "busy" || row.ID == "taken") && row.Status != "rejected" {
			t.Fatal(row)
		}
	}
}

func TestTrialAC05Sale(t *testing.T) {
	r := trialRun(t, "m1")
	if r.State != 178 || len(r.Queue) != 13 || len(r.Journal) != 182 || r.Journal[181].Original != 181 || !strings.Contains(r.Summary, "фактическая выручка 2") {
		t.Fatal(r.Summary)
	}
	m := baked(t)
	submit(t, m, trialEvent("lot", ready+1, 176, publish(4, 2)), "accepted")
	a := "A"
	exit := arrival("exit", workAt(ready+2), a, 177)
	exit.Leave, exit.Join = &a, nil
	submit(t, m, exit, "accepted")
	refuse(t, m, trialEvent("edit", ready+3, 178, trialOps{Unlist: &lotRef{"A", "lot", 1}}), "вход")
	submit(t, m, trialEvent("sold", ready+4, 178, purchaseOf(1, 1, 2)), "accepted")
	if !m.world.inventory.Profiles["A"].Away {
		t.Fatal("seller came back")
	}
	for _, inv := range []inventory{r.Inventory, m.world.inventory} {
		p, b := inv.Profiles["A"], inv.Profiles["B"]
		if p.Wallet != 6 || b.Wallet != 4 || p.Experience != 1 || p.Buyout != 1 || p.Trial.Revenue != 2 || p.Trial.Free != 0 || b.Bread != 1 || p.Bread != 0 || inv.Sources.Withdrawals != 2 || len(p.Trial.Lots) != 1 {
			t.Fatal(inv)
		}
		for _, l := range p.Trial.Lots {
			if l != (lot{2, 3, 2}) {
				t.Fatal(l)
			}
		}
	}
}

func TestTrialAC06Conditions(t *testing.T) {
	m := baked(t)
	for i, o := range []trialOps{publish(0, 2), publish(5, 2), publish(4, 0), publish(4, 1000)} {
		refuse(t, m, trialEvent(fmt.Sprint(i), ready+1+time.Duration(i), 176, o), "")
	}
	submit(t, m, trialEvent("lot", ready+5, 176, publish(4, 1)), "accepted")
	ref := lotRef{"A", "lot", 1}
	submit(t, m, trialEvent("edit", ready+6, 177, trialOps{Reprice: &priceChange{ref, 2}}), "accepted")
	self := purchaseOf(2, 1, 2)
	self.Buy.Profile = "A"
	wrong := purchaseOf(2, 1, 2)
	wrong.Buy.Seller = "C"
	for i, c := range []struct {
		o      trialOps
		reason string
	}{
		{purchaseOf(1, 1, 1), "версия лота"}, {purchaseOf(2, 1, 1), "цену"}, {purchaseOf(2, 0, 2), "количество"},
		{purchaseOf(2, 5, 2), "количество"}, {purchaseOf(2, 4, 2), "монет"}, {self, "свой"}, {wrong, "продавца"},
		{trialOps{Unlist: &ref}, "версия лота"}, {trialOps{Unlist: &lotRef{"B", "lot", 2}}, "партии"},
		{trialOps{Home: &portion{"A", "batch", 1}}, "свободных"},
	} {
		refuse(t, m, trialEvent(fmt.Sprintf("bad%d", i), ready+7+time.Duration(i), 178, c.o), c.reason)
	}
	refuse(t, m, trialEvent("oldworld", ready+17, 177, purchaseOf(2, 1, 2)), "ожидаемая версия")
	sale := trialEvent("sale", ready+18, 178, purchaseOf(2, 1, 2))
	row := submit(t, m, sale, "accepted")
	refuse(t, m, trialEvent("oldlot", ready+19, 179, purchaseOf(2, 1, 2)), "версия лота")
	changed := trialEvent("changed", ready+20, 178, purchaseOf(2, 2, 2))
	changed.Intent = sale.Intent
	submit(t, m, changed, "conflict")
	sale.ID, sale.At = "repeat", workAt(ready+21)
	if r := submit(t, m, sale, "accepted"); r.Original != row.Position || r.After != 179 {
		t.Fatal(r)
	}
	refuse(t, m, trialEvent("resale", ready+22, 179, trialOps{List: &listing{portion{"B", "batch", 1}, 2}}), "свободных")
	submit(t, m, trialEvent("remove", ready+23, 179, trialOps{Unlist: &lotRef{"A", "lot", 3}}), "accepted")
	refuse(t, m, trialEvent("gone", ready+24, 180, purchaseOf(4, 1, 2)), "открытого")
	refuse(t, m, rental("blocked", ready+25, 180), "партия")
	if m.world.inventory.Profiles["A"].Trial.Free != 3 || m.world.inventory.Profiles["A"].Bread != 0 {
		t.Fatal(last(m))
	}
	submit(t, m, trialEvent("top", ready+26, 180, publish(3, 999)), "accepted")
}

func TestTrialAC06FullSale(t *testing.T) {
	m := baked(t)
	submit(t, m, trialEvent("lot", ready+1, 176, publish(2, 2)), "accepted")
	row := submit(t, m, trialEvent("both", ready+2, 177, purchaseOf(1, 2, 2)), "accepted")
	a, b := row.Inventory.Profiles["A"], row.Inventory.Profiles["B"]
	if a.Wallet != 8 || a.Trial.Free != 2 || len(a.Trial.Lots) != 0 || b.Bread != 2 || b.Wallet != 2 || *row.Changes.Trial.Offer != (lot{2, 0, 2}) {
		t.Fatal(row)
	}
	refuse(t, m, trialEvent("closed", ready+3, 178, purchaseOf(2, 1, 2)), "открытого")
}

func TestTrialAC07Grain(t *testing.T) {
	r := trialRun(t, "quota")
	rows := r.Journal
	check := func(row entry) {
		v := row.Inventory
		a, b := v.Profiles["A"], v.Profiles["B"]
		if row.Status != "rejected" || !strings.Contains(row.Error, "квота зерна") || v.Sources.Withdrawals != 6 || a.Wallet != 6 || b.Wallet != 0 || a.Bread != 9 || b.Bread != 3 || a.Experience != 3 || a.Buyout != 3 || a.GrainRemaining != 0 || b.GrainRemaining != 3 || len(a.Trial.Lots) != 0 || a.Trial.Free != 0 {
			t.Fatal(row)
		}
	}
	for _, row := range rows {
		if row.ID == "fourth" {
			check(row)
		}
	}
	early, release, retry := rows[len(rows)-4], rows[len(rows)-3], rows[len(rows)-2]
	check(early)
	a := r.Inventory.Profiles["A"]
	if early.At != workAt(trialT+24*time.Hour-1) || early.After != 284 || release.Kind != grainRelease || release.At != workAt(trialT+24*time.Hour) || release.Inventory.Profiles["A"].GrainRemaining != 1 || retry.Original != early.Position || retry.Status != "rejected" || r.State != 286 || a.Wallet != 4 || a.GrainRemaining != 0 || a.WarehouseRemaining != 6 || a.Trial.Active.Job != "fresh" || len(r.Queue) != 4 {
		t.Fatal(early, release, retry, a)
	}
}
