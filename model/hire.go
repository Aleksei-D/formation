package model

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"
)

const hireVersion = "FM-007/v1"
const shiftStep = "shift_step"
const expirePlace = "expire_place"

type hiring struct {
	Pair    bool   `json:"pair,omitempty"`
	Price   *int   `json:"price,omitempty"`
	Long    bool   `json:"long,omitempty"`
	Profile string `json:"profile"`
	Bakery  string `json:"bakery"`
	Wage    int    `json:"wage"`
	Until   string `json:"until"`
	// An empty reference publishes. Acceptance always names the original posting.
	Place  string `json:"place,omitempty"`
	Action string `json:"action"`
}

type shift struct {
	Hidden         bool   `json:"hidden,omitempty"`
	Collection     string `json:"collection,omitempty"`
	Price          int    `json:"price,omitempty"`
	Group          string `json:"group,omitempty"`
	OtherCompleted bool   `json:"other_completed,omitempty"`
	Long           bool   `json:"long,omitempty"`
	Published      int    `json:"published,omitempty"`
	Fast           int    `json:"fast,omitempty"`
	ID             string `json:"id"`
	Bakery         string `json:"bakery"`
	Until          string `json:"until"`
	Targeted       int    `json:"targeted"`
	Cash           int    `json:"cash"`
	Worker         string `json:"worker,omitempty"`
	Progress       int    `json:"progress"`
	Touches        int    `json:"touches"`
	Next           string `json:"next,omitempty"`
}

func (s shift) wage() int { return s.Targeted + s.Cash }

type shiftChange struct {
	Meal   *meal  `json:"meal,omitempty"`
	Second *shift `json:"second,omitempty"`
	Action string `json:"action"`
	Place  shift  `json:"place"`
}

func (inv inventory) held(b string) (count, grain, bread int) {
	for _, s := range inv.Shifts {
		if s.Bakery == b {
			count++
			grain += s.units()
			bread += 4 * s.units()
		}
	}
	return
}
func (inv inventory) bakeryIndex(id string) int {
	return slices.IndexFunc(inv.Bakeries, func(b bakery) bool { return b.ID == id })
}
func (p profile) busy() bool {
	return p.Shift != "" || p.Food != nil && p.Food.Active != nil || p.Trial != nil && p.Trial.Active != nil || p.Warehouse != nil && p.Warehouse.Active != nil
}

func (m *timeline) hire(op Operation, p profile) (changes, error) {
	r := *op.Hire
	inv := &m.world.inventory
	i := inv.bakeryIndex(r.Bakery)
	if i < 0 {
		return changes{}, errors.New("неизвестная пекарня")
	}
	b := inv.Bakeries[i]
	end, err := utc(r.Until)
	if err != nil || r.Until != end.Format(time.RFC3339Nano) || !end.After(m.now) || end.After(m.now.Add(quotaPeriod)) || !validPrice(r.Wage) {
		return changes{}, errors.New("проверьте срок и ставку")
	}
	switch r.Action {
	case "post":
		if r.Profile != b.Owner || p.Business != b.ID || p.Role != "owner" {
			return changes{}, errors.New("нужен владелец")
		}
		if trialLeft(p) != 0 {
			return changes{}, errors.New("осталась личная партия")
		}
		return m.postPlaces(i, b, r, op.Intent, end)
	case "take":
		s, ok := inv.Shifts[r.Place]
		if !ok || s.Hidden || s.Long != r.Long || s.Bakery != b.ID || s.Worker != "" || s.Until != r.Until || s.wage() != r.Wage {
			return changes{}, errors.New("вакансия изменилась")
		}
		if b.Owner == r.Profile || p.busy() {
			return changes{}, errors.New("нужен другой свободный работник")
		}
		if op.Choose != nil {
			s.Fast = *op.Choose.Fast
		}
		if m.now.Add(time.Duration(40*s.units()-s.Fast*10)*stepPeriod+time.Duration(s.Fast*5)*fastPeriod).Year() > 9999 {
			return changes{}, errors.New("срок вне UTC")
		}
		m.removeShiftDeadline(s.ID, expirePlace)
		if s.Collection != "" {
			c := inv.Collections[s.Bakery]
			if c.Auto {
				end, _ := utc(c.Due)
				m.schedule(collectionDue, s.Bakery, c.ID, end)
			}
		}
		s.Worker = r.Profile
		s.Next = m.schedule(shiftStep, s.Worker, s.ID, m.now.Add(intervalAt(s.Progress, s.Fast)))
		p.Shift = s.ID
		inv.Profiles = maps.Clone(inv.Profiles)
		inv.Profiles[s.Worker] = p
		return inv.commitShift(i, b, s, "taken"), nil
	}
	return changes{}, errors.New("неизвестное действие найма")
}

func (inv *inventory) commitShift(i int, b bakery, s shift, action string) changes {
	inv.Shifts = maps.Clone(inv.Shifts)
	if inv.Shifts == nil {
		inv.Shifts = map[string]shift{}
	}
	if action == "paid" || action == "expired" {
		delete(inv.Shifts, s.ID)
	} else {
		inv.Shifts[s.ID] = s
	}
	inv.Bakeries = slices.Clone(inv.Bakeries)
	inv.Bakeries[i] = b
	return changes{Shift: &shiftChange{Action: action, Place: s}}
}
func (m *timeline) removeShiftDeadline(job, kind string) {
	m.pending = slices.DeleteFunc(m.pending, func(x scheduled) bool { return x.Deadline != nil && x.Deadline.Kind == kind && x.Deadline.Job == job })
}
func (m *timeline) shiftDeadline(item scheduled) {
	d := item.Deadline
	inv := &m.world.inventory
	s, ok := inv.Shifts[d.Job]
	if !ok {
		return
	}
	i := inv.bakeryIndex(s.Bakery)
	b := inv.Bakeries[i]
	if d.Kind == expirePlace && s.Worker == "" && d.At == s.Until && b.Owner == d.Profile {
		if s.Collection != "" {
			m.recordDeadline(item, m.cancelCollection(inv.Collections[b.ID]))
			return
		}
		b.WagesOnly += s.Targeted
		b.Cash += s.Cash
		b.Grain += s.units()
		inv.ShiftObligations -= s.wage()
		m.recordDeadline(item, inv.commitShift(i, b, s, "expired"))
	} else if d.Kind == shiftStep && s.Next == d.At && s.Worker == d.Profile {
		m.recordDeadline(item, m.progressShift(s, 0))
	}
}
func (m *timeline) progressShift(s shift, tap int) changes {
	inv := &m.world.inventory
	i := inv.bakeryIndex(s.Bakery)
	b := inv.Bakeries[i]
	prior := intervalAt(s.Progress, s.Fast)
	s.Progress += stepAt(s.Progress, s.Fast)
	if tap > 0 {
		s.Touches = tap
	}
	if s.Progress < 40*s.units() {
		changed := prior != intervalAt(s.Progress, s.Fast)
		if changed && tap != 0 {
			m.removeShiftDeadline(s.ID, shiftStep)
		}
		if tap == 0 || changed {
			s.Next = m.schedule(shiftStep, s.Worker, s.ID, m.now.Add(intervalAt(s.Progress, s.Fast)))
		}
		return inv.commitShift(i, b, s, "step")
	}
	if tap > 0 {
		m.removeShiftDeadline(s.ID, shiftStep)
	}
	s.Next = ""
	b.Bread += 4 * s.units()
	p := inv.Profiles[s.Worker]
	p.Wallet += s.wage()
	lunch := p.settleMeal(m.timestamp())
	p.Experience++
	p.Shift = ""
	inv.Profiles = maps.Clone(inv.Profiles)
	inv.Profiles[s.Worker] = p
	inv.ShiftObligations -= s.wage()
	d := inv.commitShift(i, b, s, "paid")
	d.Shift.Meal = lunch
	if c, ok := inv.Collections[b.ID]; ok && c.ID == s.Collection {
		d.Booking = m.finishCollection(c, true)
	}
	if s.Price != 0 {
		d.Sale = inv.publishBatch(s, 4*s.units())
		for id, x := range inv.Shifts {
			if x.Group == s.Group {
				x.OtherCompleted = true
				inv.Shifts[id] = x
			}
		}
	}
	return d
}

func (m *timeline) shiftTouch(p profile, t touch) (changes, error) {
	s, ok := m.world.inventory.Shifts[p.Shift]
	if !ok || t.Profile != s.Worker || t.Job != s.ID || s.Touches+1 != t.Number {
		return changes{}, fmt.Errorf("проверьте смену и номер касания %d", s.Touches+1)
	}
	return m.progressShift(s, t.Number), nil
}
