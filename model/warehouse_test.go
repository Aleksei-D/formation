package model

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"
)

func workAt(offset time.Duration) string {
	start, _ := utc(midnight)
	return start.Add(offset).Format(time.RFC3339Nano)
}

func startOrder(id, person string, offset time.Duration, v uint64) event {
	return event{ID: id, At: workAt(offset), Operation: Operation{Intent: id, Expected: &v, Start: &person}}
}

func tap(id, person, job string, n int, offset time.Duration, v uint64) event {
	return event{ID: id, At: workAt(offset), Operation: Operation{Intent: id, Expected: &v, Touch: &touch{person, job, n}}}
}

func warehouseClock(t *testing.T, owners ...string) *timeline {
	m := clock(t, beforeT)
	m.warehouse = true
	deliver(m, t, deadline("open", midnight, owners...), arrival("join", midnight, "A", 1))
	return m
}

func TestWarehouseAC01Timer(t *testing.T) {
	m := warehouseClock(t)
	deliver(m, t, startOrder("first", "A", 0, 2))
	advanceTo(m, t, midnight)
	original := encode(t, m.journal)
	for _, c := range []struct {
		at       time.Duration
		progress int
	}{
		{0, 0}, {6 * time.Second, 1}, {time.Minute - 1, 9}, {time.Minute, 10},
	} {
		advanceTo(m, t, workAt(c.at))
		v := m.world.inventory
		p := v.Profiles["A"]
		if v.Sources.WarehouseCoins != 1 || v.Fund != 0 || p.WarehouseRemaining != 5 || m.version != uint64(3+c.progress) {
			t.Fatal(c, v, m.version)
		}
		job := p.Warehouse.Active
		if c.progress < 10 {
			if job == nil || job.Job != "first" || job.Progress != c.progress || job.Next != workAt(time.Duration(c.progress+1)*6*time.Second) || v.Reserved != 1 || p.Wallet != 0 {
				t.Fatal(c, v, job)
			}
		} else if job != nil || v.Reserved != 0 || p.Wallet != 1 || m.paid != 1 {
			t.Fatal(v)
		}
	}
	if encode(t, m.journal[:3]) != original {
		t.Fatal("mutated original snapshots")
	}
	auditWarehouse(t, m.journal, 0)
}

func TestWarehouseAC02Funding(t *testing.T) {
	for _, owner := range []bool{false, true} {
		var owners []string
		if owner {
			owners = []string{"A"}
		}
		m := warehouseClock(t, owners...)
		advanceTo(m, t, midnight)
		initial := 0
		if !owner {
			initial = 1
		}
		m.world.inventory.Fund = initial // isolated fixture only
		deliver(m, t, startOrder("one", "A", time.Second, 2), startOrder("two", "A", 61*time.Second, 13))
		advanceTo(m, t, workAt(time.Second))
		v := m.world.inventory
		change := m.journal[2].Changes.Work
		source := "fund"
		if owner {
			source = "emission"
		}
		if v.Fund != 0 || v.Reserved != 1 || v.Sources.WarehouseCoins != 1-initial || change.Source != source {
			t.Fatal(v, change)
		}
		advanceTo(m, t, workAt(121*time.Second))
		v = m.world.inventory
		if v.Fund != 0 || v.Reserved != 0 || v.Sources.WarehouseCoins != 2-initial || v.Profiles["A"].Wallet != 2 {
			t.Fatal(v)
		}
		if owner && (v.Profiles["A"].Role != "owner" || v.Bakeries[0].WagesOnly != 15 || v.Bakeries[0].Grain != 3 || v.Bakeries[0].Cash != 0) {
			t.Fatal(v)
		}
		auditWarehouse(t, m.journal[2:], initial)
	}
}

func TestWarehouseAC03Touches(t *testing.T) {
	m := warehouseClock(t)
	deliver(m, t, arrival("joinB", midnight, "B", 2), startOrder("first", "A", 0, 3),
		tap("firstTap", "A", "first", 1, 1, 4), tap("dup", "A", "first", 1, 2, 5),
		tap("gap", "A", "first", 3, 3, 5), tap("theft", "B", "first", 2, 4, 5))
	for i := 2; i <= 10; i++ {
		deliver(m, t, tap(fmt.Sprint(i), "A", "first", i, time.Duration(4+i), uint64(3+i)))
	}
	deliver(m, t, startOrder("second", "A", time.Second, 14))
	advanceTo(m, t, workAt(14))
	for _, r := range m.journal[5:8] {
		if r.Status != "rejected" || r.Before != r.After {
			t.Fatal(r)
		}
	}
	if m.version != 14 || m.world.inventory.Profiles["A"].Wallet != 1 || m.world.inventory.Reserved != 0 {
		t.Fatal(m.version)
	}
	advanceTo(m, t, workAt(6*time.Second))
	if m.world.inventory.Profiles["A"].Warehouse.Active.Progress != 0 || m.version != 15 {
		t.Fatal("stale deadline")
	}
	advanceTo(m, t, workAt(61*time.Second))
	if m.world.inventory.Profiles["A"].Wallet != 2 || m.paid != 2 {
		t.Fatal("second payment")
	}
	auditWarehouse(t, m.journal, 0)
}

func TestWarehouseAC04AwayAndDeadlinePriority(t *testing.T) {
	for _, next := range []bool{false, true} {
		m := warehouseClock(t)
		deliver(m, t, startOrder("first", "A", 0, 2))
		if next {
			deliver(m, t, startOrder("second", "A", time.Minute, 13))
		} else {
			leave := arrival("exit", afterT, "A", 3)
			leave.Leave, leave.Join = leave.Join, nil
			deliver(m, t, leave, tap("late", "A", "first", 1, time.Minute, 14), arrival("back", workAt(61*time.Second), "A", 14))
		}
		advanceTo(m, t, workAt(61*time.Second))
		pos := len(m.journal) - 2
		if !next {
			pos--
		}
		payment, command := m.journal[pos], m.journal[pos+1]
		if payment.At != workAt(time.Minute) || payment.At != command.At || payment.Changes.Work.Paid != 1 || payment.Kind != autoStep || payment.Registration < command.Registration {
			t.Fatal(payment, command)
		}
		v := m.world.inventory
		if v.Profiles["A"].Wallet != 1 || v.Profiles["A"].Away || m.paid != 1 {
			t.Fatal(v)
		}
		if next {
			if v.Reserved != 1 || command.Status != "accepted" || v.Profiles["A"].Warehouse.Active.Job != "second" {
				t.Fatal(command)
			}
		} else if v.Reserved != 0 || command.Status != "rejected" || v.Profiles["A"].Warehouse.Active != nil || !payment.Inventory.Profiles["A"].Away {
			t.Fatal(command)
		}
		auditWarehouse(t, m.journal, 0)
	}
}

func TestWarehouseAC07Refusals(t *testing.T) {
	m := warehouseClock(t)
	first := startOrder("first", "A", 0, 2)
	busy := startOrder("busy", "A", 1, 3)
	deliver(m, t, startOrder("early", "A", -1, 0), startOrder("unknown", "B", 0, 2), startOrder("stale", "A", 0, 1), first, busy)
	advanceTo(m, t, workAt(54*time.Second))
	due := m.pending[0]
	if due.Deadline.Kind != autoStep {
		t.Fatal(due)
	}
	again, reject, change := first, busy, first
	again.ID, again.At = "repeat", workAt(61*time.Second)
	reject.ID, reject.At = "refusal", again.At
	b := "B"
	change.ID, change.At, change.Start = "changed", again.At, &b
	deliver(m, t, again, reject, change)
	advanceTo(m, t, workAt(time.Minute))
	before := encode(t, []any{m.world.inventory, m.journal, m.receipts, m.version, m.pending})
	m.executeDeadline(due)
	if before != encode(t, []any{m.world.inventory, m.journal, m.receipts, m.version, m.pending}) {
		t.Fatal("duplicate deadline")
	}
	advanceTo(m, t, again.At)
	for i, reason := range map[int]string{0: "открыт", 3: "неизвестный", 4: "версия", 6: "занят"} {
		if r := m.journal[i]; r.Status != "rejected" || !strings.Contains(r.Error, reason) {
			t.Fatal(i, r)
		}
	}
	for i, want := range []string{"accepted", "rejected", "conflict"} {
		r := m.journal[len(m.journal)-3+i]
		if r.Status != want || r.Original != []int{6, 7, 6}[i] || r.Changes.Work != nil || r.Before != 13 || r.After != 13 {
			t.Fatal(r)
		}
	}
	if m.world.inventory.Profiles["A"].WarehouseRemaining != 5 || m.paid != 1 || len(m.receipts) != 17 {
		t.Fatal(m.world.inventory)
	}
	auditWarehouse(t, m.journal, 0)
}

func TestWarehouseInput(t *testing.T) {
	const head = `{"version":"FM-003/v1","rules":"2.0-rc.8","initial":"2027-01-02T00:00:00Z","world":"M1","actions":[{"register":{"at":"2027-01-02T00:00:00Z","intent":"x","id":"a","expected":0,`
	const tail = `}}]}`
	for _, field := range []string{`"fund":1`, `"paid":1`, `"deadline":{}`, `"touch":{"profile":"A","number":1,"job":"x","paid":1}`, `"start":"A","start":"B"`, "legacy"} {
		input := head + field + tail
		if field == "legacy" {
			input = strings.Replace(head, "FM-003", "FM-002", 1) + `"start":"A"` + tail
		}
		var out bytes.Buffer
		if RunScenario(strings.NewReader(input), &out) == nil || out.Len() != 0 {
			t.Fatal(input)
		}
	}
	for _, field := range []string{`"touch":{}`, `"start":"A","join":"A"`, `"start":"A","touch":{}`, `"start":""`} {
		r := runDocument(t, []byte(head+field+tail))
		if r.Actions[0].Status != "rejected" || len(r.Queue) != 0 {
			t.Fatal(field)
		}
	}
}

// Reconcile each historical snapshot against the independent event ledger.
func auditWarehouse(t *testing.T, rows []entry, initial int) {
	t.Helper()
	fund, issued, reserved, paid := initial, 0, 0, 0
	for i, r := range rows {
		v := r.Inventory
		d := r.Changes.Work
		if d != nil {
			if r.After != r.Before+1 || r.Original != 0 || r.Status != "accepted" {
				t.Fatal(r)
			}
			reserved += d.Reserved
			paid += d.Paid
			switch d.Source {
			case "fund":
				fund--
			case "emission":
				issued++
			}
		}
		if i > 0 && (r.Status != "accepted" || r.Original != 0) && (r.Before != r.After || !reflect.DeepEqual(v, rows[i-1].Inventory)) {
			t.Fatal("movement on refusal/replay", r)
		}
		wallets, active, total := 0, 0, v.Fund+v.Reserved+v.Bookings+v.ShiftObligations
		for _, p := range v.Profiles {
			wallets += p.Wallet
			if p.Warehouse != nil {
				if p.Warehouse.Active != nil {
					active++
				}
				if len(p.Warehouse.Releases)+p.WarehouseRemaining != 6 {
					t.Fatal(r)
				}
			}
			if p.Wallet < 0 || p.WarehouseRemaining < 0 || p.GrainRemaining != 3 || p.Experience != 0 || p.Bread != 0 || p.Satiety != 0 || p.Buyout != 0 {
				t.Fatal(r)
			}
		}
		total += wallets
		for _, b := range v.Bakeries {
			total += b.Cash + b.WagesOnly
		}
		if total != initial+v.Sources.OpeningCoins+v.Sources.WarehouseCoins-v.Sources.Withdrawals || v.Sources.Withdrawals != 0 || v.Bookings != 0 || v.ShiftObligations != 0 || v.Reserved != active || reserved != active || fund != v.Fund || fund < 0 || v.Sources.WarehouseCoins != issued || wallets != paid {
			t.Fatal("balance", r.Position, r)
		}
	}
}

func warehouseRun(t *testing.T, name string) scenarioResult {
	t.Helper()
	raw, err := os.ReadFile("testdata/warehouse-" + name + ".json")
	if err != nil {
		t.Fatal(err)
	}
	r := runDocument(t, raw)
	for _, a := range r.Actions {
		if a.Error != "" {
			t.Fatal(a)
		}
	}
	auditWarehouse(t, r.Journal, 0)
	for _, rc := range r.Receipts {
		row := r.Journal[rc.Position-1]
		if rc.ID != row.Intent || row.After != rc.State || rc.Status != row.Status || rc.Error != row.Error || !reflect.DeepEqual(rc.Work, row.Changes.Work) {
			t.Fatal(rc)
		}
	}
	return r
}

func TestWarehouseAC05M1(t *testing.T) {
	r := warehouseRun(t, "m1")
	v := r.Inventory
	if r.State != 135 || len(r.Queue) != 12 || len(r.Journal) != 137 || v.Sources.WarehouseCoins != 12 || v.Fund != 0 || v.Reserved != 0 || len(v.Bakeries) != 0 {
		t.Fatal(v, r.State)
	}
	for i, id := range []string{"A", "B"} {
		p := v.Profiles[id]
		refusal := r.Journal[135+i]
		if p.Wallet != 6 || p.WarehouseRemaining != 0 || p.Warehouse.Active != nil || p.Role != "worker" || p.Business != "" || refusal.Status != "rejected" || !strings.Contains(refusal.Error, "2027-01-03T23:59:00Z") {
			t.Fatal(p, refusal)
		}
	}
}

func TestWarehouseAC06Quota(t *testing.T) {
	r := warehouseRun(t, "quota")
	actions := r.Actions
	if actions[len(actions)-4].Version != 137 || actions[len(actions)-2].Version != 140 || r.State != 152 {
		t.Fatal(actions)
	}
	first := len(r.Journal) - 15
	for i, kind := range []string{"release", "release", "start"} {
		e := r.Journal[first+i]
		if e.Kind != kind || e.At != "2027-01-03T23:59:00Z" || e.After != 138+uint64(i) {
			t.Fatal(e)
		}
	}
	before := r.Journal[first-1].Inventory.Profiles
	now := r.Journal[first+2].Inventory.Profiles
	end := r.Inventory.Profiles
	if before["A"].WarehouseRemaining != 0 || before["B"].WarehouseRemaining != 0 || now["A"].WarehouseRemaining != 0 || now["B"].WarehouseRemaining != 1 || end["A"].WarehouseRemaining != 1 || end["B"].WarehouseRemaining != 2 || end["A"].Wallet != 7 || end["B"].Wallet != 6 {
		t.Fatal(before, now, end)
	}
}

func TestWarehouseAC03Mixed(t *testing.T) {
	r := warehouseRun(t, "mixed")
	job := r.Journal[9].Inventory.Profiles["A"].Warehouse.Active
	if job.Progress != 7 || job.Touches != 6 || job.Next != "2027-01-02T23:59:12Z" || r.Journal[4].Kind != autoStep || r.Journal[12].Changes.Work.Paid != 1 || r.Journal[13].Status != "rejected" || r.State != 13 {
		t.Fatal(job, r.State)
	}
}

func TestWarehouseAC08Replay(t *testing.T) {
	for _, name := range []string{"one", "mixed", "m1", "quota"} {
		t.Run(name, func(t *testing.T) {
			r := warehouseRun(t, name)
			again := runDocument(t, []byte(encode(t, r.Input)))
			if !reflect.DeepEqual(r, again) {
				t.Fatal("input replay mismatch")
			}
			if name == "one" && (r.State != 13 || r.Inventory.Profiles["A"].Wallet != 1 || r.Journal[13].Original != 3) {
				t.Fatal(r.State)
			}
		})
	}
	for file, want := range map[string]string{
		"trial-m1":        "0e7b1aedce983244ef3202975b9e983d1b378934a715e0f026e0112c107efa54",
		"trial-quota":     "59f8e9e874df93f75c2b18d97f1142baa3eae086cb301eebee08469dc4fb2f2b",
		"trial-unsold":    "83fa577fb63cb979a1aa3f9be81f380ddc12357e75f028cbfa8dd99be6516da5",
		"warehouse-m1":    "b354a375364beb740540718cae443f96cb485d545b7f553933c970e0184d8d27",
		"warehouse-mixed": "860238701e3efd0ec27daa5ac40a37301003f1db32983b22ec5e0768e4951523",
		"warehouse-one":   "d0b1d283a4afb54595e97f2f13a5099f4484dfccd6a303e638efc04af272a0dd",
		"warehouse-quota": "b4a3e5568b070ca73f52a6a116f9b5547cba33cfa0ea59e3730fc37e86a9ec2b",
		"start":           "da91236461b0135b83415d6eeb52cd9c8f745b06d82cf68d06aee9bc037a249b",
		"scenario-0":      "7935775db682491481bf1262d8cc95c4f4ffa4a3949f19c1024c9747c9117665",
		"scenario-1":      "2eae06959a6fda7d5048c827ac2af8620e320f8741aea5b6a4cce18baa00223a",
		"scenario-2":      "9591375d5bb7ef7ac6e3c490c63294e08b09015e83a38d035340cf263efb0e46",
	} {
		input, err := os.ReadFile("testdata/" + file + ".json")
		if err != nil {
			t.Fatal(err)
		}
		run := RunScenario
		if file == "start" {
			run = Run
		}
		var buf bytes.Buffer
		if err := run(bytes.NewReader(input), &buf); err != nil {
			t.Fatal(err)
		}
		if got := fmt.Sprintf("%x", sha256.Sum256(buf.Bytes())); got != want {
			t.Fatal(file, got)
		}
	}
}

func TestWarehouseSimultaneousStarts(t *testing.T) {
	for _, ids := range []string{"AB", "BA"} {
		m := warehouseClock(t)
		deliver(m, t, arrival("joinB", midnight, "B", 2))
		for i, id := range ids {
			person := string(id)
			deliver(m, t, startOrder("job"+person, person, 0, uint64(3+i)))
		}
		advanceTo(m, t, workAt(24*time.Hour))
		if m.version != 27 || m.paid != 2 || len(m.pending) != 0 {
			t.Fatal(m.version, m.paid)
		}
		for i := 3; i < 27; i += 2 {
			a, b := m.journal[i], m.journal[i+1]
			if a.At != b.At || a.Registration >= b.Registration || a.Changes.Work.Profile+b.Changes.Work.Profile != ids {
				t.Fatal(a, b)
			}
		}
		for _, p := range m.world.inventory.Profiles {
			if p.Wallet != 1 || p.WarehouseRemaining != 6 {
				t.Fatal(p)
			}
		}
		auditWarehouse(t, m.journal, 0)
	}
}

func TestWarehousePresence(t *testing.T) {
	m := clock(t, beforeT)
	m.warehouse = true
	leave := arrival("out", midnight, "A", 2)
	leave.Leave, leave.Join = leave.Join, nil
	deliver(m, t, deadline("open", midnight, "A"), startOrder("missing", "A", 0, 1), arrival("join", midnight, "A", 1),
		leave, startOrder("away", "A", 0, 3), arrival("back", midnight, "A", 3), startOrder("confirmed", "A", 0, 4))
	advanceTo(m, t, midnight)
	for _, i := range []int{1, 4} {
		if m.journal[i].Status != "rejected" || m.journal[i].Error != "нужен вход профиля" {
			t.Fatal(m.journal[i])
		}
	}
	if m.version != 5 || m.world.inventory.Reserved != 1 || len(m.pending) != 2 {
		t.Fatal(m.version)
	}
	auditWarehouse(t, m.journal, 0)
}
