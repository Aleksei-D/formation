package model

import (
	"errors"
	"reflect"
	"slices"
	"time"
)

type scheduled struct {
	Registration int   `json:"registration"`
	Event        event `json:"event"`
	when         time.Time
}

type timeline struct {
	world       world
	name, rules string
	now         time.Time
	closed      bool // the initial instant is open until the first advance
	version     uint64
	registered  map[string]event
	pending     []scheduled
	journal     []entry
	receipts    []outcome
	first       map[string]int // intent to index of its first decision
}

func newTimeline(now time.Time, name, rules string) *timeline {
	return &timeline{
		name: name, rules: rules, now: now, registered: map[string]event{}, first: map[string]int{},
		pending: []scheduled{}, journal: []entry{}, receipts: []outcome{},
	}
}

func (m *timeline) timestamp() string { return m.now.Format(time.RFC3339Nano) }

func (m *timeline) register(e event) (string, error) {
	if !validID(e.ID) {
		return "", errors.New("нужен ID события")
	}
	if prev, ok := m.registered[e.ID]; ok {
		if reflect.DeepEqual(prev, e) {
			return "duplicate", nil
		}
		return "", errors.New("содержание события изменено")
	}
	when, err := utc(e.At)
	if err != nil {
		return "", err
	}
	if when.Before(m.now) || when.Equal(m.now) && m.closed {
		return "", errors.New("метка уже закрыта")
	}
	if err := e.validate(); err != nil {
		return "", err
	}
	if e.Open != nil {
		cutoff, _ := utc(e.Open.At)
		// Only a repeat can carry a past opening. Never let a late first
		// delivery create a world using a retrospective application window.
		if when.Before(cutoff) || (when.After(cutoff) && !m.hasEarlierIntent(e.Intent, when)) {
			return "", errors.New("первое открытие должно быть зарегистрировано на свой срок")
		}
	}
	m.registered[e.ID] = e
	m.pending = append(m.pending, scheduled{len(m.registered), e, when})
	return "registered", nil
}

// A scenario may schedule the repeat before advancing across the original.
func (m *timeline) hasEarlierIntent(intent string, when time.Time) bool {
	if _, ok := m.first[intent]; ok {
		return true
	}
	return slices.ContainsFunc(m.pending, func(item scheduled) bool {
		return item.Event.Intent == intent && item.when.Before(when)
	})
}

func (m *timeline) order() {
	slices.SortStableFunc(m.pending, func(a, b scheduled) int {
		if c := a.when.Compare(b.when); c != 0 {
			return c
		}
		if (a.Event.Open != nil) != (b.Event.Open != nil) {
			if a.Event.Open != nil {
				return -1
			}
			return 1
		}
		return a.Registration - b.Registration
	})
}

func (m *timeline) advance(target string) error {
	until, err := utc(target)
	if err != nil {
		return err
	}
	if until.Before(m.now) {
		return errors.New("часы нельзя переводить назад")
	}
	m.order()
	for len(m.pending) > 0 && !m.pending[0].when.After(until) {
		item := m.pending[0]
		m.pending = m.pending[1:]
		m.now = item.when
		m.execute(item)
	}
	m.now = until
	m.closed = true
	return nil
}

// Receipts are created once per intent, including refusals. A replay
// references its original position and carries no new movements.
type outcome struct {
	ID       string   `json:"intent"`
	Position int      `json:"position"`
	State    uint64   `json:"state"`
	Status   string   `json:"status"`
	Error    string   `json:"error,omitempty"`
	Opening  *receipt `json:"opening,omitempty"`
}

type changes struct {
	Grants   []grant  `json:"grants,omitempty"`
	Profile  string   `json:"profile,omitempty"`
	Presence *profile `json:"presence,omitempty"`
}

type entry struct {
	Position     int       `json:"position"`
	Registration int       `json:"registration"`
	At           string    `json:"at"`
	Kind         string    `json:"kind"`
	ID           string    `json:"id"`
	Intent       string    `json:"intent"`
	Before       uint64    `json:"before"`
	After        uint64    `json:"after"`
	Status       string    `json:"status"`
	Error        string    `json:"error,omitempty"`
	Original     int       `json:"original,omitempty"`
	Changes      changes   `json:"changes"`
	Inventory    inventory `json:"inventory"`
}

func (m *timeline) execute(item scheduled) {
	e := item.Event
	row := entry{Position: len(m.journal) + 1, Registration: item.Registration, At: m.timestamp(), Kind: e.kind(),
		ID: e.ID, Intent: e.Intent, Before: m.version}
	if idx, seen := m.first[e.Intent]; seen {
		orig := m.journal[idx]
		row.Original = orig.Position
		if reflect.DeepEqual(m.registered[orig.ID].Operation, e.Operation) {
			row.Status, row.Error = orig.Status, orig.Error
		} else {
			row.Status, row.Error = "conflict", "содержание намерения изменено"
		}
	} else {
		delta, err := m.apply(e.Operation)
		result := outcome{ID: e.Intent, Position: row.Position, Status: "accepted"}
		if err != nil {
			result.Status, result.Error = "rejected", err.Error()
		} else {
			row.Changes = delta
			if e.Open != nil {
				result.Opening = m.world.opening
			}
			if result.Opening != nil || delta.Presence != nil {
				m.version++
			}
		}
		result.State = m.version
		m.first[e.Intent] = len(m.journal)
		m.receipts = append(m.receipts, result)
		row.Status, row.Error = result.Status, result.Error
	}
	row.After = m.version
	// FM-001 creates a new profiles map on presence changes. Other
	// inventory fields are immutable after opening.
	row.Inventory = m.world.inventory
	m.journal = append(m.journal, row)
}

func (m *timeline) apply(op Operation) (changes, error) {
	if data := op.Open; data != nil {
		err := m.world.open(request{Rules: m.rules, World: m.name, Intent: op.Intent, At: data.At,
			Applications: data.Applications, Draw: data.Draw})
		if err != nil {
			return changes{}, err
		}
		return changes{Grants: m.world.opening.Grants}, nil
	}
	if *op.Expected != m.version {
		return changes{}, errors.New("ожидаемая версия не совпадает с текущей")
	}
	id := op.profileID()
	prev, known := m.world.inventory.Profiles[id]
	if err := m.world.presence(id, op.Leave != nil); err != nil {
		return changes{}, err
	}
	current := m.world.inventory.Profiles[id]
	if known && prev == current {
		return changes{}, nil
	}
	return changes{Profile: id, Presence: &current}, nil
}
