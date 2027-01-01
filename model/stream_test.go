package model

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func TestStream(t *testing.T) {
	c := opening("A", "B", "C")
	open := encode(t, c)
	other := strings.Replace(open, `"intent":"start"`, `"intent":"other"`, 1)
	altered := strings.Replace(open, `"draw":[2,0]`, `"draw":[0,1]`, 1)
	inputs := []string{`{"join":"new"}`, open, `{"leave":"C"}`, `{"join":"D"}`, open, other, altered, `{"leave":"unknown"}`, open}
	var out bytes.Buffer
	if err := Run(strings.NewReader(strings.Join(inputs, "\n")), &out); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != len(inputs) {
		t.Fatal(out.String())
	}
	var original, afterJoin string
	for i, line := range lines {
		var r result
		if err := json.Unmarshal([]byte(line), &r); err != nil {
			t.Fatal(err)
		}
		refused := i == 0 || (i >= 5 && i <= 7)
		if (r.Error != "") != refused {
			t.Fatal(i, line)
		}
		if i == 0 {
			if r.Receipt != nil {
				t.Fatal(line)
			}
			continue
		}
		if i == 1 {
			original = encode(t, r.Receipt)
		}
		if encode(t, r.Receipt) != original || r.Receipt == nil {
			t.Fatal(i, line)
		}
		if i >= 2 && !r.Inventory.Profiles["C"].Away {
			t.Fatal(i, line)
		}
		if i == 3 {
			if r.Inventory.Profiles["D"].Role != "worker" {
				t.Fatal(line)
			}
			afterJoin = encode(t, r.Inventory)
		}
		if i >= 4 && encode(t, r.Inventory) != afterJoin {
			t.Fatal(i, line)
		}
	}
}

func TestInvalidJSONCommands(t *testing.T) {
	good := encode(t, opening("A", "B", "C"))
	for _, bad := range []string{
		`{}`, `null`, `{"join":"A","leave":"B"}`, `{"join":"A","join":"B"}`, `{"Join":"A"}`,
		`{"unknown":"A"}`, `{"join":"\uD800"}`,
		strings.Replace(good, `"draw":[2,0]`, `"draw":[null,0]`, 1),
		strings.Replace(good, `"draw":[2,0]`, `"draw":[2,0],"draw":[]`, 1),
		strings.Replace(good, `"draw":[2,0]`, `"draw":[4294967296,0]`, 1),
		strings.Replace(good, `"draw":[2,0]`, `"draw":null`, 1),
		strings.Replace(good, `"profile":"A"`, `"profile":"\uD800"`, 1),
	} {
		var out bytes.Buffer
		if err := Run(strings.NewReader(good+"\n"+bad+"\n"+good), &out); err != nil {
			t.Fatal(err)
		}
		lines := strings.Split(strings.TrimSpace(out.String()), "\n")
		if len(lines) != 3 || lines[0] != lines[2] || !strings.Contains(lines[1], `"error":`) {
			t.Fatal(bad, out.String())
		}
	}
	for _, broken := range []string{"", `{"open":`} {
		if Run(strings.NewReader(broken), &bytes.Buffer{}) == nil {
			t.Fatal("invalid stream", broken)
		}
	}
}

func TestEmptyDraw(t *testing.T) {
	var w world
	c := opening()
	c.Open.Draw = []uint32{}
	r := send(t, &w, c)
	if encode(t, r.Receipt.Winners) != "[]" || encode(t, r.Receipt.Grants) != "[]" {
		t.Fatal(r)
	}
	c.Open.Draw = nil
	if r := w.apply(c); r.Error == "" {
		t.Fatal("missing draw on retry")
	}
}

func TestRejectedIntent(t *testing.T) {
	c := opening("A", "B", "C")
	c.Open.Draw = []uint32{4294967295, 1}
	bad := encode(t, c)
	fixed := encode(t, opening("A"))
	newID := strings.Replace(fixed, `"intent":"start"`, `"intent":"new"`, 1)
	input := []string{bad, bad, fixed, newID, bad, fixed, newID}
	var out bytes.Buffer
	if err := Run(strings.NewReader(strings.Join(input, "\n")), &out); err != nil {
		t.Fatal(err)
	}
	dec := json.NewDecoder(&out)
	var got [7]result
	for i := range got {
		if err := dec.Decode(&got[i]); err != nil {
			t.Fatal(err)
		}
	}
	if got[0].Error != "недостаточно данных для жеребьёвки" || encode(t, got[0]) != encode(t, got[1]) || got[2].Error != "содержание намерения изменено" || got[2].Receipt != nil || encode(t, got[2].Inventory) != encode(t, got[0].Inventory) {
		t.Fatal("lost refusal or changed input accepted", got[2])
	}
	if got[3].Error != "" || got[3].Receipt == nil || got[3].Receipt.ID != "new" || got[3].Inventory.Sources.OpeningCoins != 15 || got[4].Error != got[0].Error || got[5].Error != got[2].Error || got[6].Error != "" {
		t.Fatal("incorrect retry after opening", got)
	}
	for _, r := range got[4:] {
		if encode(t, r.Inventory) != encode(t, got[3].Inventory) || encode(t, r.Receipt) != encode(t, got[3].Receipt) {
			t.Fatal("second grant", r)
		}
	}
}

func TestFieldAliases(t *testing.T) {
	good := encode(t, opening("A", "B", "C"))
	for _, alias := range []string{`"application\u017f":[],`, `"ruleſ":"2.0-rc.8",`} {
		bad := strings.Replace(good, `"draw":`, alias+`"draw":`, 1)
		var out bytes.Buffer
		if err := Run(strings.NewReader(strings.Join([]string{bad, good, bad, good}, "\n")), &out); err != nil {
			t.Fatal(err)
		}
		d := json.NewDecoder(&out)
		var got [4]result
		for i := range got {
			if err := d.Decode(&got[i]); err != nil {
				t.Fatal(err)
			}
		}
		if got[0].Error == "" || got[0].Receipt != nil || got[1].Error != "" || got[1].Inventory.Sources.OpeningCoins != 30 || got[2].Error == "" || encode(t, got[2].Inventory) != encode(t, got[1].Inventory) || encode(t, got[3]) != encode(t, got[1]) {
			t.Fatal("ambiguous JSON key", alias)
		}
	}
}
