package model

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func scenarioFile(t *testing.T, n int) []byte {
	t.Helper()
	input, err := os.ReadFile(fmt.Sprintf("testdata/scenario-%d.json", n))
	if err != nil {
		t.Fatal(err)
	}
	return input
}

func runDocument(t *testing.T, input []byte) scenarioResult {
	t.Helper()
	var buf bytes.Buffer
	if err := RunScenario(bytes.NewReader(input), &buf); err != nil {
		t.Fatal(err)
	}
	var r scenarioResult
	if err := json.Unmarshal(buf.Bytes(), &r); err != nil {
		t.Fatal(err)
	}
	return r
}

func TestScenarioOrderM4(t *testing.T) {
	r := runDocument(t, scenarioFile(t, 2))
	if r.Actions[3].Clock != beforeT || r.Actions[3].Version != 0 || r.Actions[4].Version != 2 || r.Actions[5].Status != "duplicate" {
		t.Fatal(r.Actions)
	}
	if len(r.Journal) != 7 || len(r.Receipts) != 4 || r.State != 3 || len(r.Queue) != 1 || r.Queue[0].Event.ID != "future" {
		t.Fatal(r)
	}
	for i, id := range []string{"world", "enter", "old", "away", "again", "changed", "lookup"} {
		row := r.Journal[i]
		if row.ID != id || row.Position != i+1 || row.After != []uint64{1, 2, 2, 3, 3, 3, 3}[i] ||
			row.Status != []string{"accepted", "accepted", "rejected", "accepted", "accepted", "conflict", "accepted"}[i] ||
			row.Original != []int{0, 0, 0, 0, 2, 2, 1}[i] {
			t.Fatalf("step %d: %+v", i+1, row)
		}
	}
	if !slices.Equal(r.Receipts[0].Opening.Winners, []string{"C", "A"}) || r.Journal[0].Inventory.Profiles["B"] != worker() ||
		r.Journal[1].Inventory.Profiles["D"] != worker() || len(r.Journal[0].Inventory.Profiles) != 3 ||
		!reflect.DeepEqual(r.Journal[1].Inventory, r.Journal[2].Inventory) {
		t.Fatal(r.Journal)
	}
	// Isolate a stale command immediately after the opening, without D joining first.
	in := r.Input
	in.Actions = append([]action{}, in.Actions[1:5]...)
	x, err := simulate(in)
	if err != nil || x.State != 1 || x.Journal[1].Status != "rejected" || !reflect.DeepEqual(x.Inventory, x.Journal[0].Inventory) {
		t.Fatal(x, err)
	}
}

func TestScenarioInventory(t *testing.T) {
	for n := 0; n <= 2; n++ {
		r := runDocument(t, scenarioFile(t, n))
		first := r.Journal[0]
		v := first.Inventory
		if r.Version != scenarioVersion || first.After != 1 || len(v.Bakeries) != n || len(first.Changes.Grants) != n ||
			v.Sources != (sources{OpeningCoins: 15 * n, OpeningGrain: 3 * n}) || v.Fund != 0 || v.Reserved != 0 || v.Bookings != 0 || v.ShiftObligations != 0 {
			t.Fatal(n, v)
		}
		for _, b := range v.Bakeries {
			if b.Cash != 0 || b.WagesOnly != 15 || b.Grain != 3 || b.Bread != 0 {
				t.Fatal(b)
			}
		}
		for _, p := range v.Profiles {
			if p.Wallet != 0 || p.Experience != 0 || p.GrainRemaining != 3 || p.WarehouseRemaining != 6 ||
				(p.Role == "owner") != p.PreparationUsed {
				t.Fatal(p)
			}
		}
		if n == 0 && (len(v.Profiles) != 0 || r.Receipts[0].Opening == nil || len(r.Receipts[0].Opening.Grants) != 0) {
			t.Fatal(v)
		}
		op := r.Receipts[0].Opening.Input
		raw := []byte(encode(t, command{Open: &op}))
		if n == 2 {
			var err error
			raw, err = os.ReadFile("testdata/start.json")
			if err != nil {
				t.Fatal(err)
			}
		}
		var out bytes.Buffer
		if err := Run(bytes.NewReader(raw), &out); err != nil {
			t.Fatal(err)
		}
		var legacy result
		if err := json.Unmarshal(out.Bytes(), &legacy); err != nil {
			t.Fatal(err)
		}
		if legacy.Version != "FM-001/v1" || legacy.Error != "" || !reflect.DeepEqual(legacy.Receipt, r.Receipts[0].Opening) ||
			!reflect.DeepEqual(legacy.Inventory, v) {
			t.Fatalf("legacy mismatch: %d", n)
		}
	}
}

func TestScenarioStrict(t *testing.T) {
	const header = `{"version":"FM-002/v1","rules":"2.0-rc.8","world":"M4","initial":"2027-01-02T00:00:00Z","actions":[`
	for _, input := range []string{header + `null]}`, header + `{"test":true}]}`, header + `{"advance":"a","advance":"b"}]}`,
		header + `{"Advance":"x"}]}`, header + `]}{}`, strings.Replace(header, "FM-002", "FM-999", 1) + "]}",
		strings.Replace(header, "2.0-rc.8", "old", 1) + "]}", strings.Replace(header, "00Z", "00+00:00", 1) + "]}"} {
		var out bytes.Buffer
		if RunScenario(strings.NewReader(input), &out) == nil || out.Len() != 0 {
			t.Fatal(input)
		}
	}
	r := runDocument(t, []byte(header+`
 {"advance":"bad"},
 {"register":{"id":"a","at":"2027-01-02T00:00:00Z","intent":"x","join":"A"}},
 {"register":{"id":"b","at":"2027-01-02T00:00:00Z","intent":"x","expected":0,"join":"A","leave":"A"}},
 {"advance":"2027-01-02T00:00:00Z","register":{}},
 {"register":{"id":"a","at":"2027-01-02T00:00:00Z","intent":"x","expected":0,"join":"A"}}
 ]}`))
	for _, a := range r.Actions[:4] {
		if a.Status != "rejected" || a.Error == "" {
			t.Fatal(a)
		}
	}
	if len(r.Journal) != 0 || len(r.Queue) != 1 || r.Queue[0].Registration != 1 || r.State != 0 {
		t.Fatal(r)
	}
}

// Run the same input in separate address spaces, including independently
// initialized map iteration order. Separate test runner output from JSON.
func TestScenarioReplay(t *testing.T) {
	if os.Getenv("FORMATION_REPLAY_CHILD") == "1" {
		if err := RunScenario(os.Stdin, os.Stdout); err != nil {
			t.Fatal(err)
		}
		return
	}
	for n := 0; n <= 2; n++ {
		input := scenarioFile(t, n)
		replay := func() []byte {
			cmd := exec.Command(os.Args[0], "-test.run=^TestScenarioReplay$")
			cmd.Env = append(os.Environ(), "FORMATION_REPLAY_CHILD=1")
			cmd.Stdin = bytes.NewReader(input)
			raw, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("%v: %s", err, raw)
			}
			data, _, ok := bytes.Cut(raw, []byte("\n"))
			if !ok || !json.Valid(data) {
				t.Fatalf("invalid output: %s", raw)
			}
			return data
		}
		a, b := replay(), replay()
		if !bytes.Equal(a, b) {
			var x, y scenarioResult
			if json.Unmarshal(a, &x) == nil && json.Unmarshal(b, &y) == nil {
				for i, row := range x.Journal {
					if i >= len(y.Journal) || !reflect.DeepEqual(row, y.Journal[i]) {
						t.Fatalf("scenario %d: first journal divergence at %d", n, i+1)
					}
				}
			}
			t.Fatalf("scenario %d: full result mismatch", n)
		}
	}
}
