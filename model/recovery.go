package model

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"maps"
	"reflect"
	"slices"
	"strings"
)

// An in-memory commit point includes the queue and the registration ledger.
// Entries, input payloads and nested inventory values are immutable after
// publication. Clone the mutable indexes and slice backing arrays before
// processing the next item, including when restoring the same point twice.
type checkpoint struct {
	state     timeline
	committed bool
	seal      [sha256.Size]byte
}

func (m *timeline) stage() *checkpoint {
	s := *m
	s.pending = slices.Clone(m.pending)
	s.registered = maps.Clone(m.registered)
	s.first = maps.Clone(m.first)
	s.world.attempts = maps.Clone(m.world.attempts)
	s.journal = slices.Clone(m.journal)
	s.receipts = slices.Clone(m.receipts)
	return &checkpoint{state: s}
}

func (m *timeline) checkpoint() *checkpoint {
	c := m.stage()
	c.seal = c.state.checksum()
	c.committed = true
	return c
}
func (c *checkpoint) restore() (*timeline, error) {
	if c == nil || !c.committed {
		return nil, errors.New("нет подтверждённой записи")
	}
	s := &c.state
	if c.seal != s.checksum() {
		return nil, errors.New("неполный снимок очереди или расчёта")
	}
	ri := 0
	for i, row := range s.journal {
		if row.Position != i+1 {
			return nil, errors.New("пропуск в журнале")
		}
		if row.Original > 0 {
			if row.Original > i || s.journal[row.Original-1].Intent != row.Intent {
				return nil, errors.New("нет исходной команды")
			}
			continue
		}
		if !strings.HasPrefix(row.Intent, internalPrefix) {
			if index, ok := s.first[row.Intent]; !ok || index != i {
				return nil, errors.New("нет исходной позиции")
			}
		}
		if ri == len(s.receipts) {
			return nil, errors.New("нет квитанции")
		}
		r := s.receipts[ri]
		ri++
		d := row.Changes
		if !reflect.DeepEqual([]any{d.Solo, d.Booking, d.Close, d.Sale, d.Shift, d.Business, d.Food, d.Trial, d.Work}, []any{r.Solo, r.Booking, r.Close, r.Sale, r.Shift, r.Business, r.Food, r.Trial, r.Work}) {
			return nil, errors.New("неполный расчёт")
		}
		if r.Position != row.Position || r.ID != row.Intent || r.State != row.After || r.Status != row.Status || r.Error != row.Error {
			return nil, errors.New("нарушена связь квитанции и события")
		}
	}
	if ri != len(s.receipts) {
		return nil, errors.New("лишние квитанции")
	}
	if len(s.journal) > 0 && (s.journal[len(s.journal)-1].After != s.version || !reflect.DeepEqual(s.journal[len(s.journal)-1].Inventory, s.world.inventory)) {
		return nil, errors.New("неполная версия")
	}
	restored := s.stage()
	return &restored.state, nil
}

// Process one queued operation on a private branch. Stopping before
// publishing the new pointer leaves the previous operation recoverable.
// No clock advance or fresh registration is needed to retry the item.
func (c *checkpoint) processNext() (*checkpoint, error) {
	m, err := c.restore()
	if err != nil {
		return nil, err
	}
	if len(m.pending) == 0 {
		return nil, errors.New("очередь пуста")
	}
	m.order()
	m.executeNext()
	return &checkpoint{state: *m}, nil
}

// Cover the internal dispatch times as well as the public JSON timestamps.
// This detects a torn in-memory copy, not malicious modification.
func (m *timeline) checksum() [sha256.Size]byte {
	h := sha256.New()
	enc := json.NewEncoder(h)
	for _, v := range []any{m.name, m.rules, m.now, m.closed, m.serial, m.paid, m.exchange, m.warehouse, m.version, m.registered, m.first, m.pending, m.world.opening, m.world.inventory, m.receipts, m.journal} {
		if err := enc.Encode(v); err != nil {
			panic(err)
		}
	}
	for _, item := range m.pending {
		if err := enc.Encode(item.when); err != nil {
			panic(err)
		}
	}
	var digest [sha256.Size]byte
	copy(digest[:], h.Sum(nil))
	return digest
}
