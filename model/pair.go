package model

import (
	"errors"
	"maps"
	"time"
)

const pairVersion = "FM-011/v1"

// Validate all resources before either place is visible. Allocate the
// targeted balance in place order so each return has its own source.
func (m *timeline) postPlaces(i int, b bakery, r hiring, id string, end time.Time) (changes, error) {
	inv := &m.world.inventory
	n := 1
	if r.Pair {
		n = 2
	}
	units := 1
	if r.Long {
		units = 2
	}
	count, _, bread := inv.held(b.ID)
	if b.Paused || count+n > 2 || b.Bread+bread+4*units*n > 16 || b.Grain < units*n || b.WagesOnly+b.Cash < r.Wage*n {
		return changes{}, errors.New("нет обеспечения места")
	}
	var result changes
	for j := 0; j < n; j++ {
		key := id
		if j > 0 {
			key = internalPrefix + "second/" + id
		}
		target := min(b.WagesOnly, r.Wage)
		s := shift{Long: r.Long, ID: key, Bakery: b.ID, Until: r.Until, Targeted: target, Cash: r.Wage - target}
		if r.Price != nil {
			s.Price = *r.Price
			s.Group = id
		}
		b.WagesOnly -= target
		b.Cash -= s.Cash
		b.Grain -= units
		if m.exchange {
			s.Published = len(m.journal) + 1
		}
		inv.ShiftObligations += s.wage()
		m.schedule(expirePlace, b.Owner, key, end)
		d := inv.commitShift(i, b, s, "posted")
		if j == 0 {
			result = d
		} else {
			result.Shift.Second = &s
		}
	}
	return result, nil
}

// Only a completed job can add to the shelf. Never restore a withdrawn
// listing or overwrite a price the seller changed between completions.
func (inv *inventory) publishBatch(s shift, n int) *saleChange {
	inv.Shelf = maps.Clone(inv.Shelf)
	if inv.Shelf == nil {
		inv.Shelf = map[string]shelfLot{}
	}
	key := internalPrefix + "batch/" + s.Group
	old, ok := inv.Shelf[key]
	if ok && old.Price == s.Price && old.Version == 1 {
		old.Quantity += n
		old.Version++
	} else {
		if ok || s.OtherCompleted {
			key = internalPrefix + "extra/" + s.Group
		}
		old = shelfLot{s.Bakery, lot{1, n, s.Price}}
	}
	inv.Shelf[key] = old
	return &saleChange{Bakery: s.Bakery, Lot: key, Offer: &old.lot}
}
