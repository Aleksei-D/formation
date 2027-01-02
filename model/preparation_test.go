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

const foodT = ready + time.Nanosecond

func eatBread(id, who string, at time.Duration, v uint64) event {
	return event{ID: id, At: workAt(at), Operation: Operation{Intent: id, Expected: &v, Eat: &who}}
}

func prepare(id, who string, at time.Duration, v uint64, base, fast, portions int) event {
	return event{ID: id, At: workAt(at), Operation: Operation{Intent: id, Expected: &v, Prepare: &prepareRequest{who, base, &fast, &portions}}}
}

func leaveWork(id, who string, at time.Duration, v uint64) event {
	e := arrival(id, workAt(at), who, v)
	e.Leave, e.Join = e.Join, nil
	return e
}

func afterSale(t *testing.T) *timeline {
	t.Helper()
	input := trialRun(t, "m1").Input
	m := clock(t, input.Initial)
	m.name = input.World
	m.warehouse = true
	for _, a := range input.Actions {
		if a.Register != nil {
			deliver(m, t, *a.Register)
		} else {
			advanceTo(m, t, *a.Advance)
		}
	}
	if m.version != 178 || m.timestamp() != workAt(ready) || len(m.journal) != 182 || len(m.receipts) != 180 || len(m.pending) != 13 {
		t.Fatal("M1 prefix", m.version)
	}
	return m
}

func foodRun(t *testing.T, name string) scenarioResult {
	t.Helper()
	raw, err := os.ReadFile("testdata/food-" + name + ".json")
	if err != nil {
		t.Fatal(err)
	}
	r := runDocument(t, raw)
	for _, a := range r.Actions {
		if a.Error != "" {
			t.Fatal(a)
		}
	}
	prefix := trialRun(t, "m1")
	in := r.Input
	in.Version = trialVersion
	in.Actions = in.Actions[:len(prefix.Input.Actions)]
	if !reflect.DeepEqual(in, prefix.Input) || !reflect.DeepEqual(r.Journal[:182], prefix.Journal) || !reflect.DeepEqual(r.Receipts[:180], prefix.Receipts) {
		t.Fatal("M1 history changed")
	}
	return r
}

func TestFoodAC01Choice(t *testing.T) {
	for _, eat := range []bool{false, true} {
		m := afterSale(t)
		before := m.world.inventory
		b := before.Profiles["B"]
		if b.Bread != 1 || b.Satiety != 0 || b.Food != nil {
			t.Fatal(b)
		}
		if eat {
			row := submit(t, m, eatBread("eat", "B", foodT, 178), "accepted")
			p := row.Inventory.Profiles["B"]
			if row.After != 179 || p.Satiety != 2 || p.Bread != 0 || p.Food.Eaten != 1 || *p.Food.Open != (loaf{"sale1", 1}) {
				t.Fatal(row)
			}
			p.Bread, p.Satiety, p.Food = 1, 0, nil
			if p != b || before.Profiles["A"] != row.Inventory.Profiles["A"] {
				t.Fatal("side effects")
			}
		} else {
			submit(t, m, leaveWork("exit", "B", foodT, 178), "accepted")
			submit(t, m, arrival("back", workAt(foodT+time.Minute), "B", 179), "accepted")
			if !reflect.DeepEqual(m.world.inventory, before) {
				t.Fatal("implicit consumption")
			}
		}
	}
}

func firstJob(t *testing.T) *timeline {
	m := afterSale(t)
	deliver(m, t, eatBread("meal", "B", foodT, 178), prepare("first", "B", foodT, 179, 10, 1, 0))
	advanceTo(m, t, workAt(foodT))
	if m.version != 180 || last(m).Changes.Food.Remaining != 1 {
		t.Fatal(last(m))
	}
	return m
}

func TestFoodAC02Deadlines(t *testing.T) {
	for _, again := range []bool{true, false} {
		m := firstJob(t)
		if again {
			deliver(m, t, prepare("second", "B", foodT+10*time.Second, 185, 10, 1, 0))
		}
		for i := 1; i <= 2; i++ {
			at := foodT + time.Duration(i)*10*time.Second
			advanceTo(m, t, workAt(at-1))
			p := m.world.inventory.Profiles["B"]
			if p.Buyout != i-1 || p.Food.Active.FastSteps != 4 || p.Satiety != 2-i {
				t.Fatal(p)
			}
			advanceTo(m, t, workAt(at))
			row := m.journal[182+6*i]
			if row.At != workAt(at) || row.After != uint64(179+6*i) || row.Changes.Food.Credit != 1 || row.Inventory.Profiles["B"].Buyout != i {
				t.Fatal(row)
			}
			if !again {
				advanceTo(m, t, workAt(at+time.Minute))
				p = m.world.inventory.Profiles["B"]
				if p.Food.Active != nil || p.Buyout != 1 || p.Satiety != 1 || m.version != 185 || len(m.pending) != 13 {
					t.Fatal(p)
				}
				break
			}
		}
	}
}

func TestFoodAC03KeepHalf(t *testing.T) {
	m := firstJob(t)
	submit(t, m, prepare("plain", "B", foodT+11*time.Second, 185, 10, 0, 0), "accepted")
	submit(t, m, leaveWork("exit", "B", foodT+12*time.Second, 186), "accepted")
	end := foodT + 71*time.Second
	advanceTo(m, t, workAt(end-1))
	if last(m).Changes.Food.Work.NormalSteps != 9 {
		t.Fatal(last(m))
	}
	advanceTo(m, t, workAt(end))
	p := m.world.inventory.Profiles["B"]
	if !p.Away || p.Satiety != 1 || p.Buyout != 2 || *p.Food.Open != (loaf{"sale1", 1}) {
		t.Fatal(p)
	}
	submit(t, m, arrival("back", workAt(end+1), "B", 197), "accepted")
	row := submit(t, m, prepare("quick", "B", end+2, 198, 10, 1, 0), "accepted")
	if row.Changes.Food.Used[0] != (half{loaf{"sale1", 1}, 2}) {
		t.Fatal(row)
	}
	advanceTo(m, t, workAt(end+2+10*time.Second))
	p = m.world.inventory.Profiles["B"]
	if p.Food.Elapsed != 80*time.Second || p.Buyout != 3 || p.Satiety != 0 || p.Experience != 0 || p.Wallet != 4 || len(m.pending) != 13 {
		t.Fatal(p)
	}
	auditFood(t, m.journal, m.receipts)

	m = baked(t)
	for i, o := range []trialOps{publish(4, 2), {Unlist: &lotRef{"A", "listed", 1}}, {Home: &portion{"A", "batch", 1}}} {
		submit(t, m, trialEvent([]string{"listed", "remove", "home"}[i], foodT+time.Duration(i), m.version, o), "accepted")
	}
	row = submit(t, m, prepare("own", "A", foodT+3, m.version, 10, 1, 1), "accepted")
	if row.Changes.Food.Used[0] != (half{loaf{"home", 1}, 1}) || row.Changes.Food.Remaining != 1 {
		t.Fatal(row)
	}
	advanceTo(m, t, workAt(foodT+3+10*time.Second))
	if m.world.inventory.Profiles["A"].Buyout != 2 {
		t.Fatal(last(m))
	}
	auditFood(t, m.journal, m.receipts)
}

func TestFoodAC04Touches(t *testing.T) {
	m := earn(t, 0)
	submit(t, m, prepare("zero", "A", 1, 2, 10, 0, 0), "accepted")
	for n := 1; n <= 6; n++ {
		submit(t, m, tap(fmt.Sprint(n), "A", "zero", n, 1+time.Duration(n), m.version), "accepted")
	}
	advanceTo(m, t, workAt(1+10*time.Second))
	j := last(m).Changes.Food.Work
	if j.NormalSteps != 7 || j.Touches != 6 || j.Automatic != 1 || j.Next != workAt(1+12*time.Second) {
		t.Fatal(j)
	}
	advanceTo(m, t, workAt(1+24*time.Second))
	if last(m).Changes.Food.Work.NormalSteps != 10 || last(m).Changes.Food.Credit != 1 {
		t.Fatal(last(m))
	}
	for _, seconds := range []int{0, 4} {
		m = firstJob(t)
		at := foodT + time.Duration(seconds)*time.Second
		if seconds != 0 {
			advanceTo(m, t, workAt(at))
		}
		refuse(t, m, tap("gap", "B", "first", 2, at+1, m.version), "касание")
		for n := 1; n <= 5-seconds/2; n++ {
			submit(t, m, tap(fmt.Sprint(n), "B", "first", n, at+time.Duration(n*3), m.version), "accepted")
			if n == 1 {
				refuse(t, m, tap("dup", "B", "first", 1, at+4, m.version), "касание")
				refuse(t, m, tap("other", "B", "foreign", 2, at+5, m.version), "активной")
			}
		}
		j = last(m).Changes.Food.Work
		if j.Touches+j.Automatic != 5 || j.Automatic != seconds/2 || j.Next != "" || j.FastSteps != 5 {
			t.Fatal(j)
		}
		advanceTo(m, t, workAt(foodT+12*time.Second))
		if m.version != 185 || len(m.pending) != 13 {
			t.Fatal(last(m))
		}
	}
	m = firstJob(t)
	deliver(m, t, tap("late", "B", "first", 1, foodT+10*time.Second, 185))
	advanceTo(m, t, workAt(foodT+10*time.Second))
	if last(m).Status != "rejected" || last(m).Before != 185 || m.version != 185 || m.world.inventory.Profiles["B"].Buyout != 1 {
		t.Fatal(last(m))
	}
}

// Earn each credit through the public commands and the real clock.
func plainUntil(t *testing.T, m *timeline, who string, target int) time.Duration {
	t.Helper()
	at := foodT
	for n := m.world.inventory.Profiles[who].Buyout; n < target; n++ {
		base := 10
		if n >= 24 {
			base = 30
		}
		v := m.version
		submit(t, m, prepare(fmt.Sprintf("plain%d", n), who, at, v, base, 0, 0), "accepted")
		at += time.Duration(base) * 6 * time.Second
		advanceTo(m, t, workAt(at))
		p := m.world.inventory.Profiles[who]
		c := last(m).Changes.Food
		if p.Buyout != n+1 || p.Food.Active != nil || c.Price != 38-n || c.Credit != 1 || c.Work.NormalSteps != base || m.version != v+1+uint64(base) {
			t.Fatal(n, last(m))
		}
		at++
	}
	return at
}

func TestFoodAC05Buyout(t *testing.T) {
	for who, steps := range map[string]int{"A": 680, "B": 690} {
		m := afterSale(t)
		before := m.world.inventory.Profiles[who]
		lotBefore := encode(t, m.world.inventory.Profiles["A"].Trial)
		at := plainUntil(t, m, who, 39)
		p := m.world.inventory.Profiles[who]
		if p.Food.Elapsed != time.Duration(steps)*6*time.Second || p.Bread != before.Bread || p.Food.Spent != 0 || p.Business != "" || p.PreparationUsed || p.Role != "worker" || lotBefore != encode(t, m.world.inventory.Profiles["A"].Trial) || len(m.journal) != 182+steps+39-before.Buyout {
			t.Fatal(p)
		}
		refuse(t, m, prepare("extra", who, at, m.version, 30, 0, 0), "недоступна")
		auditFood(t, m.journal, m.receipts)
	}
	refuse(t, earn(t, 0, "A"), prepare("owner", "A", 1, 2, 10, 0, 0), "недоступна")
}

func secondLoaf(t *testing.T, m *timeline, at time.Duration) {
	o := purchaseOf(2, 1, 2)
	o.Buy.Lot = "lot1"
	submit(t, m, trialEvent("sale2", at, m.version, o), "accepted")
}

func TestFoodAC06Intervals(t *testing.T) {
	for fast, seconds := range []int{180, 130, 80, 30} {
		m := afterSale(t)
		at := plainUntil(t, m, "B", 24)
		if fast == 3 {
			refuse(t, m, prepare("short", "B", at, m.version, 30, 3, 2), "не хватает")
			secondLoaf(t, m, at+1)
			at += 2
		}
		v := m.version
		row := submit(t, m, prepare("long", "B", at, v, 30, fast, (fast+1)/2), "accepted")
		if len(row.Changes.Food.Used) != fast || row.Changes.Food.Remaining != fast%2 {
			t.Fatal(row)
		}
		if fast == 1 {
			advanceTo(m, t, workAt(at+16*time.Second-1))
			j := last(m).Changes.Food.Work
			if j.FastSteps != 5 || j.NormalSteps != 0 || j.Next != workAt(at+16*time.Second) {
				t.Fatal(j)
			}
			advanceTo(m, t, workAt(at+16*time.Second))
			if last(m).Changes.Food.Work.NormalSteps != 1 {
				t.Fatal(last(m))
			}
		}
		end := at + time.Duration(seconds)*time.Second
		advanceTo(m, t, workAt(end-1))
		steps := 30 - 5*fast
		if last(m).Changes.Food.Work.Automatic != steps-1 {
			t.Fatal(last(m))
		}
		advanceTo(m, t, workAt(end))
		c := last(m).Changes.Food
		if c.Work.Automatic != steps || c.Work.NormalSteps != 30-10*fast || c.Work.FastSteps != 5*fast || c.Credit != 1 || c.Price != 14 || m.version != v+1+uint64(steps) {
			t.Fatal(last(m))
		}
		auditFood(t, m.journal, m.receipts)
	}
}

func TestFoodAC06SwitchAndRemainder(t *testing.T) {
	m := afterSale(t)
	at := plainUntil(t, m, "B", 24)
	submit(t, m, prepare("long", "B", at, m.version, 30, 1, 1), "accepted")
	for n := 1; n <= 3; n++ {
		deliver(m, t, tap(fmt.Sprint(n), "B", "long", n, at+4*time.Second, m.version+1+uint64(n)))
	}
	advanceTo(m, t, workAt(at+10*time.Second-1))
	j := last(m).Changes.Food.Work
	if j.FastSteps != 5 || j.NormalSteps != 0 || j.Touches != 3 || j.Automatic != 2 || j.Next != workAt(at+10*time.Second) || len(m.pending) != 14 {
		t.Fatal(j)
	}
	advanceTo(m, t, workAt(at+10*time.Second))
	if last(m).Changes.Food.Work.NormalSteps != 1 {
		t.Fatal(last(m))
	}
	advanceTo(m, t, workAt(at+124*time.Second))
	if last(m).Changes.Food.Credit != 1 || m.world.inventory.Profiles["B"].Food.Spent != 1 {
		t.Fatal(last(m))
	}
	auditFood(t, m.journal, m.receipts)

	m = afterSale(t)
	at = plainUntil(t, m, "B", 23)
	secondLoaf(t, m, at)
	submit(t, m, prepare("simple", "B", at+1, m.version, 10, 1, 1), "accepted")
	at += 10*time.Second + 2
	advanceTo(m, t, workAt(at-1))
	refuse(t, m, prepare("tooMany", "B", at, m.version, 30, 3, 2), "точный")
	c := submit(t, m, prepare("rest", "B", at+1, m.version, 30, 3, 1), "accepted").Changes.Food
	if c.Remaining != 0 || len(c.Opened) != 1 || !reflect.DeepEqual(c.Used, []half{{loaf{"sale1", 1}, 2}, {loaf{"sale2", 1}, 1}, {loaf{"sale2", 1}, 2}}) {
		t.Fatal(c)
	}
	auditFood(t, m.journal, m.receipts)
}

func TestFoodAC07Refusals(t *testing.T) {
	m := afterSale(t)
	refuse(t, m, eatBread("lot", "A", foodT, 178), "дома")
	refuse(t, m, prepare("short", "A", foodT+1, 178, 10, 1, 1), "дома")
	refuse(t, m, eatBread("old", "B", foodT+2, 177), "версия")
	refuse(t, m, prepare("oldStart", "B", foodT+3, 177, 10, 1, 1), "версия")
	for i, a := range [][3]int{{30, 1, 1}, {10, 2, 1}, {10, -1, 0}, {10, 1, 2}, {10, 0, 1}, {10, 1, 0}, {10, 1, -1}} {
		refuse(t, m, prepare(fmt.Sprintf("bad%d", i), "B", foodT+4+time.Duration(i), 178, a[0], a[1], a[2]), "")
	}
	secondLoaf(t, m, foodT+20)
	submit(t, m, eatBread("eat", "B", foodT+21, 179), "accepted")
	refuse(t, m, eatBread("more", "B", foodT+22, 180), "остаток")
	refuse(t, m, prepare("excess", "B", foodT+23, 180, 10, 1, 1), "точный")
	submit(t, m, leaveWork("exit", "B", foodT+24, 180), "accepted")
	refuse(t, m, prepare("away", "B", foodT+25, 181, 10, 1, 0), "вход")
	refuse(t, m, eatBread("absent", "B", foodT+26, 181), "вход")
	if m.world.inventory.Profiles["B"].Satiety != 2 {
		t.Fatal(last(m))
	}
	auditFood(t, m.journal, m.receipts)

	const at = 3*time.Minute + 1
	for _, start := range []event{rental("oven", at, 35), startOrder("store", "A", at, 35), prepare("prep", "A", at, 35, 10, 0, 0)} {
		m = earn(t, 3)
		submit(t, m, start, "accepted")
		refuse(t, m, prepare("prep2", "A", at+1, 36, 10, 0, 0), "занят")
		if start.Prepare != nil {
			refuse(t, m, startOrder("warehouse", "A", at+2, 36), "занят")
			refuse(t, m, rental("rent", at+3, 36), "занят")
		}
	}
	m = firstJob(t)
	refuse(t, m, tap("wrong", "A", "first", 1, foodT+1, 180), "активной")
}

func TestFoodAC07Input(t *testing.T) {
	raw, err := os.ReadFile("testdata/food-m1.json")
	if err != nil {
		t.Fatal(err)
	}
	for _, change := range [][2]string{
		{foodVersion, trialVersion}, {foodVersion, warehouseVersion}, {foodVersion, scenarioVersion},
		{`"fast":1`, `"fast":0.5`}, {`"portions":0`, `"portions":0.5`},
		{`"rent":"A"`, `"rent":"A","fast":1`}, {`"start":"B"`, `"start":"B","fast":1`},
	} {
		invalid := strings.ReplaceAll(string(raw), change[0], change[1])
		var buf bytes.Buffer
		if invalid == string(raw) || RunScenario(strings.NewReader(invalid), &buf) == nil || buf.Len() != 0 {
			t.Fatal(change)
		}
	}
	m := afterSale(t)
	for i := 0; i < 6; i++ {
		e := prepare("bad", "B", foodT, 178, 10, 1, 1)
		switch i {
		case 0:
			e.Prepare.Fast = nil
		case 1:
			e.Prepare.Portions = nil
		case 2:
			e.Expected = nil
		case 3:
			e.Rent = &e.Prepare.Profile
		case 4:
			e.Start = &e.Prepare.Profile
		case 5:
			e.Eat = &e.Prepare.Profile
		}
		if _, err := m.register(e); err == nil || len(m.pending) != 13 || len(m.receipts) != 180 || m.version != 178 {
			t.Fatal(i)
		}
	}
}

func TestFoodAC08Retry(t *testing.T) {
	m := afterSale(t)
	commands := []event{eatBread("no", "A", foodT, 178), eatBread("eat", "B", foodT, 178), prepare("job", "B", foodT, 179, 10, 1, 0), tap("manual", "B", "job", 1, foodT, 180)}
	deliver(m, t, commands...)
	advanceTo(m, t, workAt(foodT+8*time.Second-1))
	var final scheduled
	for _, s := range m.pending {
		if s.Deadline.Kind == prepareStep {
			final = s
		}
	}
	if final.Deadline == nil {
		t.Fatal("missing final deadline")
	}
	advanceTo(m, t, workAt(foodT+8*time.Second))
	if m.version != 185 || last(m).Changes.Food.Credit != 1 {
		t.Fatal(last(m))
	}
	count := len(m.journal)
	m.executeDeadline(final)
	if len(m.journal) != count {
		t.Fatal("duplicate deadline")
	}
	before, queue := encode(t, m.world.inventory), encode(t, m.pending)
	receipts := encode(t, m.receipts)
	for _, e := range commands {
		e.ID += "again"
		e.At = workAt(foodT + 9*time.Second)
		deliver(m, t, e)
		e.ID += "changed"
		switch e.kind() {
		case "eat":
			other := "A"
			if *e.Eat == "A" {
				other = "B"
			}
			e.Eat = &other
		case "prepare":
			e.Prepare = prepare("job", "B", foodT, 179, 10, 0, 0).Prepare
		case "touch":
			e.Touch = &touch{"B", "job", 2}
		}
		deliver(m, t, e)
	}
	advanceTo(m, t, workAt(foodT+9*time.Second))
	for i, r := range m.journal[count:] {
		orig := m.journal[182+i/2]
		if r.Original != orig.Position || i%2 == 0 && (r.Status != orig.Status || r.Error != orig.Error) || i%2 == 1 && r.Status != "conflict" {
			t.Fatal(r)
		}
	}
	if m.version != 185 || before != encode(t, m.world.inventory) || queue != encode(t, m.pending) || receipts != encode(t, m.receipts) {
		t.Fatal("replayed effect")
	}
	auditFood(t, m.journal, m.receipts)
}

func TestFoodAC08Order(t *testing.T) {
	a, b := eatBread("eat", "B", foodT, 178), prepare("job", "B", foodT, 178, 10, 1, 1)
	for _, pair := range [][2]event{{a, b}, {b, a}} {
		m := afterSale(t)
		deliver(m, t, pair[:]...)
		advanceTo(m, t, workAt(foodT))
		if m.version != 179 || m.journal[182].ID != pair[0].ID || last(m).Status != "rejected" || !strings.Contains(last(m).Error, "версия") || m.world.inventory.Profiles["B"].Food.Eaten != 1 {
			t.Fatal(last(m))
		}
		auditFood(t, m.journal, m.receipts)
	}
	jump, steps := firstJob(t), firstJob(t)
	for _, m := range []*timeline{jump, steps} {
		deliver(m, t, prepare("next", "B", foodT+10*time.Second, 185, 10, 1, 0))
	}
	for i := 1; i <= 20; i++ {
		advanceTo(steps, t, workAt(foodT+time.Duration(i)*time.Second))
	}
	advanceTo(jump, t, workAt(foodT+20*time.Second))
	if !reflect.DeepEqual(jump, steps) {
		t.Fatal("time partition changed result")
	}
}

func TestFoodAC03DeliveryOffsets(t *testing.T) {
	m := baked(t)
	submit(t, m, trialEvent("home", foodT, 176, trialOps{Home: &portion{"A", "batch", 2}}), "accepted")
	for i := 0; i < 3; i++ {
		portions := 1 - i%2
		at := foodT + 1 + time.Duration(i)*11*time.Second
		row := submit(t, m, prepare(fmt.Sprint(i), "A", at, m.version, 10, 1, portions), "accepted")
		if row.Changes.Food.Used[0] != (half{loaf{"home", 1 + i/2}, 1 + i%2}) {
			t.Fatal(row)
		}
		advanceTo(m, t, workAt(at+10*time.Second))
	}
	auditFood(t, m.journal, m.receipts)
}

func TestFoodAC07TimeLimit(t *testing.T) {
	m := afterSale(t)
	advanceTo(m, t, "9999-12-31T23:59:50Z")
	e := prepare("late", "B", foodT, m.version, 10, 1, 1)
	e.At = "9999-12-31T23:59:51Z"
	refuse(t, m, e, "UTC")
}
