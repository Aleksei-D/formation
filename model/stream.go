package model

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"unicode/utf8"
)

type command struct {
	Open  *request `json:"open,omitempty"`
	Join  string   `json:"join,omitempty"`
	Leave string   `json:"leave,omitempty"`
}

type result struct {
	Version   string    `json:"version"`
	Error     string    `json:"error,omitempty"`
	Receipt   *receipt  `json:"receipt"`
	Inventory inventory `json:"inventory"`
	Summary   string    `json:"summary"`
}

func (w *world) report(err error) result {
	inv := w.inventory
	out := result{Version: "FM-001/v1", Receipt: w.opening, Inventory: inv}
	if err != nil {
		out.Error = err.Error()
		out.Summary = "Отказ. " + out.Error
	} else {
		out.Summary = fmt.Sprintf("Мир %s. Профилей %d, пекарен %d, на зарплаты %d монет, зерна %d.",
			w.opening.Input.World, len(inv.Profiles), len(inv.Bakeries), inv.Sources.OpeningCoins, inv.Sources.OpeningGrain)
	}
	return out
}

func (w *world) apply(c command) result {
	switch {
	case c.Open != nil:
		return w.report(w.open(*c.Open))
	case c.Join != "":
		return w.report(w.presence(c.Join, false))
	case c.Leave != "":
		return w.report(w.presence(c.Leave, true))
	default:
		return w.report(errors.New("нет команды"))
	}
}

// Reject duplicate keys and nulls before decoding. In particular a null
// inside draw must never silently turn into a winning zero.
func validateValue(d *json.Decoder) error {
	tok, err := d.Token()
	if err != nil {
		return err
	}
	if tok == nil {
		return errors.New("значение null недопустимо")
	}
	if tok != json.Delim('{') && tok != json.Delim('[') {
		return nil
	}
	keys := map[string]bool{}
	for d.More() {
		if tok == json.Delim('{') {
			key, err := d.Token()
			if err != nil {
				return err
			}
			name := key.(string)
			// encoding/json folds Unicode aliases (including ſ to s).
			// The v1 field names are exclusively lower-case ASCII letters.
			for _, ch := range name {
				if ch < 'a' || ch > 'z' {
					return fmt.Errorf("недопустимое имя поля %q", name)
				}
			}
			if keys[name] {
				return fmt.Errorf("повтор поля %q", name)
			}
			keys[name] = true
		}
		if err := validateValue(d); err != nil {
			return err
		}
	}
	_, err = d.Token()
	return err
}

func parse(raw json.RawMessage) (command, error) {
	var c command
	if !utf8.Valid(raw) {
		return c, errors.New("нужен UTF-8")
	}
	if err := validateValue(json.NewDecoder(bytes.NewReader(raw))); err != nil {
		return c, err
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(&c); err != nil {
		return c, err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return c, err
	}
	if len(fields) != 1 {
		return c, errors.New("ожидается ровно одна команда")
	}
	return c, nil
}

// Run processes a sequence of JSON objects in order. Each invocation owns
// a fresh world. Domain refusals are results; a broken stream stops the run.
func Run(in io.Reader, out io.Writer) error {
	d := json.NewDecoder(in)
	enc := json.NewEncoder(out)
	var w world
	for i := 0; ; i++ {
		var raw json.RawMessage
		if err := d.Decode(&raw); err != nil {
			if err == io.EOF && i > 0 {
				return nil
			}
			return fmt.Errorf("команда %d: %w", i+1, err)
		}
		c, err := parse(raw)
		var r result
		if err != nil {
			r = w.report(err)
		} else {
			r = w.apply(c)
		}
		if err := enc.Encode(r); err != nil {
			return err
		}
	}
}
