package model

import "errors"

const mealVersion = "FM-016/v1"

type meal struct {
	Choice    string `json:"choice"`
	Credit    int    `json:"credit"`
	Portion   loaf   `json:"portion"`
	First     string `json:"first_job"`
	Second    string `json:"second_job"`
	Completed string `json:"completed,omitempty"`
}

func (p profile) planCredit() int {
	if p.PreparationUsed || p.Business != "" {
		return 0
	}
	limit := simpleLimit
	if p.Draft != nil && p.Draft.Work.Activity == "" && p.Draft.Work.Base == 10 {
		limit--
	}
	return min(3, max(0, limit-p.Buyout))
}

// The immutable food ledger identifies the first half across jobs.
// Only a warehouse order or an accepted paid shift can supply it.
func (m *timeline) firstPaid(portion loaf, id string) string {
	for i := len(m.journal) - 1; i >= 0; i-- {
		row := m.journal[i]
		d := row.Changes
		if d.Food == nil || d.Food.Profile != id {
			continue
		}
		for _, u := range d.Food.Used {
			if u.Loaf != portion || u.Number != 1 {
				continue
			}
			if d.Work != nil && d.Work.Reserved == 1 || d.Shift != nil && d.Shift.Action == "taken" {
				return row.Intent
			}
			return ""
		}
	}
	return ""
}

func (m *timeline) selectMeal(p profile, c *foodChange, intent, choice string) (*meal, error) {
	if p.LastMeal != "" {
		last, _ := utc(p.LastMeal)
		if m.now.Before(last.Add(quotaPeriod)) {
			return nil, errors.New("окно обеда закрыто")
		}
	}
	credit := 3
	if choice == "plan" {
		credit = p.planCredit()
	}
	if credit == 0 || choice != "plan" && choice != "pattern" {
		return nil, errors.New("результат обеда недоступен")
	}
	for i, u := range c.Used {
		if u.Number != 2 {
			continue
		}
		first := intent
		if i == 0 {
			first = m.firstPaid(u.Loaf, c.Profile)
		}
		if first != "" {
			return &meal{Choice: choice, Credit: credit, Portion: u.Loaf, First: first, Second: intent}, nil
		}
	}
	return nil, errors.New("нужны две половины одной порции на оплачиваемой работе")
}
func (p *profile) settleMeal(now string) *meal {
	if p.Meal == nil {
		return nil
	}
	r := *p.Meal
	r.Completed = now
	if r.Choice == "plan" {
		p.Buyout += r.Credit
	} else {
		p.Exercises += r.Credit
	}
	p.LastMeal = now
	p.Meal = nil
	return &r
}

// A hint is only a view. Empty cheaper offers participate in price selection.
func (inv inventory) hint(id string) string {
	p, ok := inv.Profiles[id]
	if !ok || !p.Joined || p.Away {
		return ""
	}
	best, high, winner := 1000, 0, ""
	for _, c := range inv.Collections {
		s, held := inv.Shifts[c.ID]
		if c.Bakery == p.Business || !c.Auto || c.Locked || !held || s.Collection != c.ID || !s.Hidden || s.Worker != "" || s.wage() < 1 || c.Price > best || p.Wallet < c.Price {
			continue
		}
		if c.Price < best {
			best, high, winner = c.Price, 0, ""
		}
		n := c.count()
		if n > high {
			high, winner = n, c.ID
		} else if n == high {
			winner = ""
		}
	}
	return winner
}

func (m *timeline) rentFast(op Operation, p profile) (changes, error) {
	q := op.Solo
	next, c, err := m.consume(q.Profile, p, 40, q.Fast, q.Portions)
	if err != nil {
		return changes{}, err
	}
	d, err := m.rent(q.Profile, op.Intent, next, q.Fast)
	if err == nil && q.Fast > 0 {
		d.Food = c
	}
	return d, err
}
