package model

import (
	"errors"
	"maps"
	"slices"
	"strings"
	"time"
)

const exchangeVersion = "FM-009/v1"

type offer struct {
	Place     string `json:"place,omitempty"`
	Bakery    string `json:"bakery,omitempty"`
	Until     string `json:"until,omitempty"`
	Wage      int    `json:"wage"`
	Base      int    `json:"base"`
	Payer     string `json:"payer"`
	Recipient string `json:"recipient"`
}
type choice struct {
	Lunch    string `json:"lunch,omitempty"`
	Profile  string `json:"profile"`
	Offer    offer  `json:"offer"`
	Fast     *int   `json:"fast"`
	Portions *int   `json:"portions"`
}

func (s shift) units() int {
	if s.Long {
		return 2
	}
	return 1
}
func (inv inventory) board(id string) []offer {
	p := inv.Profiles[id]
	if p.busy() || !p.Joined || p.Away {
		return nil
	}
	var result []offer
	for _, s := range inv.Shifts {
		if s.Hidden || s.Worker != "" || s.Bakery == p.Business {
			continue
		}
		result = append(result, offer{s.ID, s.Bakery, s.Until, s.wage(), 40 * s.units(), s.Bakery, s.Bakery})
	}
	if p.WarehouseRemaining > 0 {
		result = append(result, offer{Wage: 1, Base: 10, Payer: "warehouse", Recipient: "warehouse"})
	}
	slices.SortFunc(result, func(a, b offer) int {
		if d := b.Wage*a.Base - a.Wage*b.Base; d != 0 {
			return d
		}
		if a.Place == b.Place {
			return 0
		}
		if a.Place == "" {
			return 1
		}
		if b.Place == "" {
			return -1
		}
		if diff := inv.Shifts[a.Place].Published - inv.Shifts[b.Place].Published; diff != 0 {
			return diff
		}
		return strings.Compare(a.Place, b.Place)
	})
	return result
}

func (m *timeline) choose(op Operation, p profile) (changes, error) {
	q := *op.Choose
	o := q.Offer
	view := m.world.inventory
	if op.Solo != nil {
		view.Profiles = maps.Clone(view.Profiles)
		view.Profiles[q.Profile] = p
	}
	if !slices.Contains(view.board(q.Profile), o) {
		return changes{}, errors.New("обновите предложение и подтвердите выбор")
	}
	fast, n := *q.Fast, *q.Portions
	p, c, err := m.consume(q.Profile, p, o.Base, fast, n)
	if err != nil {
		return changes{}, err
	}
	if q.Lunch != "" {
		p.Meal, err = m.selectMeal(p, c, op.Intent, q.Lunch)
		if err != nil {
			return changes{}, err
		}
		c.Meal = p.Meal
	}
	// Food changes are local copies until the chosen start has succeeded.
	var d changes

	if o.Place == "" {
		d, err = m.startWarehouse(op.Intent, q.Profile, p, fast > 0)
	} else {
		op.Hire = &hiring{Action: "take", Profile: q.Profile, Bakery: o.Bakery, Until: o.Until, Wage: o.Wage, Place: o.Place, Long: o.Base == 80}
		d, err = m.hire(op, p)
	}
	if err == nil && fast > 0 {
		d.Food = c
	}
	return d, err
}
func intervalAt(progress, fast int) time.Duration {
	if progress < 10*fast {
		return fastPeriod
	}
	return stepPeriod
}
func stepAt(progress, fast int) int {
	if progress < 10*fast {
		return 2
	}
	return 1
}

func (m *timeline) consume(id string, p profile, base, fast, n int) (profile, *foodChange, error) {
	if fast < 0 || fast > base/10 || n != (max(0, fast-p.Satiety)+1)/2 || n > p.Bread {
		return p, nil, errors.New("проверьте расход хлеба")
	}
	var f foodState
	if p.Food != nil {
		f = *p.Food
	}
	c := &foodChange{Profile: id, Opened: m.nextLoaves(id, f.Eaten, n), Price: p.roomPrice()}
	if len(c.Opened) != n {
		return p, nil, errors.New("нет доставки")
	}
	used := 0
	for i := 0; i < fast; i++ {
		if p.Satiety == 0 {
			f.Open = &c.Opened[used]
			used++
			f.Eaten++
			p.Bread--
			p.Satiety = 2
		}
		c.Used = append(c.Used, half{*f.Open, 3 - p.Satiety})
		f.Spent++
		p.Satiety--
		if p.Satiety == 0 {
			f.Open = nil
		}
	}
	c.Remaining = p.Satiety
	if fast > 0 {
		p.Food = &f
	}
	return p, c, nil
}
