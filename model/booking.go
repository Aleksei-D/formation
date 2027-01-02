package model

import (
	"errors"
	"maps"
	"slices"
	"time"
)

const bookingVersion = "FM-012/v1"
const collectionDue = "delivery_due"

type bookingRequest struct {
	Profile    string `json:"profile"`
	Bakery     string `json:"bakery"`
	Action     string `json:"action"`
	Collection string `json:"collection,omitempty"`
	Due        string `json:"due,omitempty"`
	Price      int    `json:"price,omitempty"`
	Wage       int    `json:"wage,omitempty"`
	Quantity   int    `json:"quantity,omitempty"`
	Total      int    `json:"total,omitempty"`
	Order      string `json:"order,omitempty"`
}

func (q bookingRequest) valid() bool {
	if !validID(q.Profile) || !validID(q.Bakery) {
		return false
	}
	x := bookingRequest{Action: q.Action, Profile: q.Profile, Bakery: q.Bakery}
	switch q.Action {
	case "manual", "auto":
		x.Price, x.Due = q.Price, q.Due
		if q.Action == "auto" {
			x.Wage = q.Wage
		}
	case "cancel", "withdraw", "book", "hire":
		if !validID(q.Collection) {
			return false
		}
		x.Collection = q.Collection
		switch q.Action {
		case "withdraw":
			x.Order = q.Order
		case "book":
			x.Price, x.Quantity, x.Total, x.Due = q.Price, q.Quantity, q.Total, q.Due
		case "hire":
			x.Quantity, x.Wage = q.Quantity, q.Wage
		}
	default:
		return false
	}
	return x == q
}

type reservation struct {
	ID       string `json:"id"`
	Buyer    string `json:"buyer"`
	Quantity int    `json:"quantity"`
	Cost     int    `json:"cost"`
}
type collection struct {
	ID     string        `json:"id"`
	Bakery string        `json:"bakery"`
	Price  int           `json:"price"`
	Due    string        `json:"due"`
	Auto   bool          `json:"auto"`
	Locked bool          `json:"locked"`
	Orders []reservation `json:"orders"`
}

func (c collection) count() int {
	n := 0
	for _, o := range c.Orders {
		n += o.Quantity
	}
	return n
}

type bookingChange struct {
	Action string        `json:"action"`
	ID     string        `json:"id"`
	Orders []reservation `json:"orders,omitempty"`
}

func (inv *inventory) saveCollection(c collection) {
	inv.Collections = maps.Clone(inv.Collections)
	if inv.Collections == nil {
		inv.Collections = map[string]collection{}
	}
	inv.Collections[c.Bakery] = c
}

func (m *timeline) booking(op Operation, p profile) (changes, error) {
	q := *op.Booking
	inv := &m.world.inventory
	i := inv.bakeryIndex(q.Bakery)
	if i < 0 {
		return changes{}, errors.New("нет такой пекарни")
	}
	b := inv.Bakeries[i]
	if (b.Owner == q.Profile) == (q.Action == "book" || q.Action == "withdraw") {
		return changes{}, errors.New("проверьте права на сбор")
	}
	c, exists := inv.Collections[b.ID]
	var d changes
	delta := &bookingChange{Action: q.Action, ID: c.ID}
	if q.Action == "auto" || q.Action == "manual" {
		end, err := utc(q.Due)
		if b.Paused || exists || !validPrice(q.Price) || err != nil || q.Due != end.Format(time.RFC3339Nano) || !end.After(m.now) || end.After(m.now.Add(quotaPeriod)) {
			return changes{}, errors.New("сбор уже открыт или неверны условия")
		}
		c = collection{ID: op.Intent, Bakery: b.ID, Due: q.Due, Price: q.Price, Auto: q.Action == "auto"}
		delta.ID = c.ID
		if c.Auto {
			cutoff := end.Add(-240 * time.Second)
			if !cutoff.After(m.now) {
				return changes{}, errors.New("нужно больше 240 секунд")
			}
			d, err = m.secureCollection(i, b, c, q.Wage, cutoff, true)
			if err != nil {
				return changes{}, err
			}
		} else {
			m.schedule(collectionDue, b.ID, c.ID, end)
		}
	} else {
		if !exists || q.Collection != c.ID {
			return changes{}, errors.New("сбор изменился")
		}
		if q.Action == "cancel" {
			if inv.Shifts[c.ID].Worker != "" {
				return changes{}, errors.New("работа уже принята")
			}
			return m.cancelCollection(c), nil
		}
		if c.Locked {
			return changes{}, errors.New("состав закреплён")
		}
		switch q.Action {
		case "book":
			if q.Due != c.Due || q.Price != c.Price || q.Quantity < 1 || q.Quantity > 4-c.count() || q.Total != q.Price*q.Quantity || p.Wallet < q.Total {
				return changes{}, errors.New("проверьте срок, сумму и количество")
			}
			o := reservation{op.Intent, q.Profile, q.Quantity, q.Total}
			c.Orders = append(slices.Clone(c.Orders), o)
			delta.Orders = []reservation{o}
			p.Wallet -= o.Cost
			inv.Bookings += o.Cost
			inv.Profiles = maps.Clone(inv.Profiles)
			inv.Profiles[q.Profile] = p
			if c.Auto && c.count() == 4 {
				c.Locked = true
				s := inv.Shifts[c.ID]
				s.Hidden = false
				s.Published = len(m.journal) + 1
				d = inv.commitShift(i, b, s, "published")
			}
		case "withdraw":
			j := slices.IndexFunc(c.Orders, func(o reservation) bool { return o.ID == q.Order && o.Buyer == q.Profile })
			if j < 0 {
				return changes{}, errors.New("нет своей заявки")
			}
			o := c.Orders[j]
			delta.Orders = []reservation{o}
			c.Orders = slices.Delete(slices.Clone(c.Orders), j, j+1)
			p.Wallet += o.Cost
			inv.Bookings -= o.Cost
			inv.Profiles = maps.Clone(inv.Profiles)
			inv.Profiles[q.Profile] = p
		case "hire":
			if c.Auto || q.Quantity < 1 || q.Quantity != c.count() {
				return changes{}, errors.New("подтвердите фактическое количество")
			}
			end, _ := utc(c.Due)
			var err error
			d, err = m.secureCollection(i, b, c, q.Wage, end, false)
			if err != nil {
				return changes{}, err
			}
			c.Locked = true
		}
	}
	inv.saveCollection(c)
	d.Booking = delta
	return d, nil
}
func (m *timeline) secureCollection(i int, b bakery, c collection, wage int, end time.Time, hidden bool) (changes, error) {
	if !validPrice(wage) || trialLeft(m.world.inventory.Profiles[b.Owner]) > 0 {
		return changes{}, errors.New("проверьте ставку и личный остаток")
	}
	h := hiring{Wage: wage, Until: end.Format(time.RFC3339Nano)}
	d, err := m.postPlaces(i, b, h, c.ID, end)
	if err != nil {
		return changes{}, err
	}
	s := d.Shift.Place
	s.Hidden = hidden
	s.Collection = c.ID
	d.Shift.Place = s
	m.world.inventory.Shifts[s.ID] = s
	return d, nil
}

// A reserved wage is independent of the buyers' money. Once accepted,
// only the buyers are refunded on a missed deadline.
func (m *timeline) cancelCollection(c collection) changes {
	inv := &m.world.inventory
	var d changes
	if s, ok := inv.Shifts[c.ID]; ok && s.Worker == "" {
		i := inv.bakeryIndex(c.Bakery)
		b := inv.Bakeries[i]
		b.WagesOnly += s.Targeted
		b.Cash += s.Cash
		b.Grain++
		inv.ShiftObligations -= s.wage()
		m.removeShiftDeadline(c.ID, expirePlace)
		d = inv.commitShift(i, b, s, "expired")
	}
	d.Booking = m.finishCollection(c, false)
	return d
}
func (m *timeline) finishCollection(c collection, deliver bool) *bookingChange {
	inv := &m.world.inventory
	m.removeShiftDeadline(c.ID, collectionDue)
	inv.Collections = maps.Clone(inv.Collections)
	delete(inv.Collections, c.Bakery)
	inv.Profiles = maps.Clone(inv.Profiles)
	i := inv.bakeryIndex(c.Bakery)
	inv.Bakeries = slices.Clone(inv.Bakeries)
	action := "refund"
	if deliver {
		action = "deliver"
	}
	for _, o := range c.Orders {
		p := inv.Profiles[o.Buyer]
		inv.Bookings -= o.Cost
		if deliver {
			p.Bread += o.Quantity
			inv.Bakeries[i].Bread -= o.Quantity
			inv.Bakeries[i].Cash += o.Cost
		} else {
			p.Wallet += o.Cost
		}
		inv.Profiles[o.Buyer] = p
	}
	return &bookingChange{action, c.ID, c.Orders}
}
func (c *bookingChange) delivery(id string) int {
	if c == nil || c.Action != "deliver" {
		return 0
	}
	n := 0
	for _, o := range c.Orders {
		if o.Buyer == id {
			n += o.Quantity
		}
	}
	return n
}
