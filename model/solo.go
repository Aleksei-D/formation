package model

import (
	"errors"
	"maps"
	"slices"
	"sort"
	"time"
)

const soloVersion = "FM-014/v1"

type soloRequest struct {
	Lunch    string `json:"lunch,omitempty"`
	Profile  string `json:"profile"`
	Action   string `json:"action"`
	Bakery   string `json:"bakery,omitempty"`
	Job      string `json:"job,omitempty"`
	Offer    *offer `json:"offer,omitempty"`
	Long     bool   `json:"long,omitempty"`
	Fast     int    `json:"fast,omitempty"`
	Portions int    `json:"portions,omitempty"`
}
type soloChange struct {
	Action   string  `json:"action"`
	Grain    int     `json:"grain,omitempty"`
	Released []shift `json:"released,omitempty"`
	Draft    *draft  `json:"draft,omitempty"`
}
type draft struct {
	Work      preparation   `json:"work"`
	Remaining time.Duration `json:"remaining_ns"`
	Elapsed   time.Duration `json:"elapsed_ns"`
}

func (q soloRequest) valid() bool {
	if !validID(q.Profile) {
		return false
	}
	x := soloRequest{Profile: q.Profile, Action: q.Action}
	switch q.Action {
	case "resume", "replace":
		if !validID(q.Job) {
			return false
		}
		x.Job = q.Job
		if q.Action == "replace" {
			if q.Offer == nil || q.Offer.Place == "" {
				return false
			}
			x.Lunch = q.Lunch
			x.Offer, x.Fast, x.Portions = q.Offer, q.Fast, q.Portions
		}
	case "bake", "gather", "pause", "restart":
		if !validID(q.Bakery) {
			return false
		}
		x.Bakery = q.Bakery
		if q.Action == "bake" || q.Action == "gather" {
			x.Fast, x.Portions = q.Fast, q.Portions
		}
		if q.Action == "bake" {
			x.Long = q.Long
		}
	case "rent":
		x.Fast, x.Portions = q.Fast, q.Portions
	case "train":
	default:
		return false
	}
	return x == q
}

func (m *timeline) solo(op Operation, p profile) (changes, error) {
	q := *op.Solo
	inv := &m.world.inventory
	if q.Action == "replace" {
		return m.replaceWork(op, p)
	}
	if q.Bakery != "" && p.Business != q.Bakery {
		return changes{}, errors.New("нет своей пекарни")
	}
	i := inv.bakeryIndex(q.Bakery)
	if q.Action == "pause" || q.Action == "restart" {
		return m.pauseBakery(i, q.Action)
	}
	if p.busy() {
		return changes{}, errors.New("профиль уже занят")
	}
	if q.Action == "rent" {
		return m.rentFast(op, p)
	}
	if q.Action == "resume" {
		if p.Draft == nil || p.Draft.Work.Job != q.Job {
			return changes{}, errors.New("нет такого черновика")
		}
		j := p.Draft.Work
		remaining := time.Duration(5*j.Fast-j.FastSteps)*fastPeriod + time.Duration(j.Base-j.Fast*10-j.NormalSteps)*stepPeriod
		if m.now.Add(remaining-j.interval()+p.Draft.Remaining).Year() > 9999 {
			return changes{}, errors.New("срок вне UTC")
		}
		j.Started = m.now.Add(-p.Draft.Elapsed).Format(time.RFC3339Nano)
		j.Next = m.schedule(prepareStep, q.Profile, j.Job, m.now.Add(p.Draft.Remaining))
		p.Draft = nil
		f := *p.Food
		f.Active = &j
		return m.saveFood(q.Profile, p, f, &foodChange{Profile: q.Profile, Work: &j}), nil
	}
	if q.Action == "train" && p.Draft != nil {
		return changes{}, errors.New("продолжите черновик")
	}
	base := 10
	s := shift{ID: op.Intent, Worker: q.Profile, Bakery: q.Bakery, Long: q.Long, Fast: q.Fast}
	if i >= 0 {
		b := inv.Bakeries[i]
		n, _, pending := inv.held(b.ID)
		if b.Paused || b.Bread+pending+4*s.units() > 16 {
			return changes{}, errors.New("пауза или нет места для хлеба")
		}
		if q.Action == "gather" {
			if b.Grain != 0 || n != 0 {
				return changes{}, errors.New("есть зерно или партия")
			}
			base = 30
		} else {
			if n >= 2 || b.Grain < s.units() {
				return changes{}, errors.New("нет места или зерна")
			}
			base = 40 * s.units()
		}
	}
	if m.now.Add(time.Duration(base)*stepPeriod).Year() > 9999 {
		return changes{}, errors.New("срок вне UTC")
	}
	p, c, err := m.consume(q.Profile, p, base, q.Fast, q.Portions)
	if err != nil {
		return changes{}, err
	}
	if q.Action == "bake" {
		b := inv.Bakeries[i]
		b.Grain -= s.units()
		s.Next = m.schedule(shiftStep, q.Profile, s.ID, m.now.Add(intervalAt(0, s.Fast)))
		p.Shift = s.ID
		inv.Profiles = maps.Clone(inv.Profiles)
		inv.Profiles[q.Profile] = p
		d := inv.commitShift(i, b, s, "own")
		if q.Fast != 0 {
			d.Food = c
		}
		return d, nil
	}
	var f foodState
	if p.Food != nil {
		f = *p.Food
	}
	j := &preparation{Activity: q.Action, Job: op.Intent, Started: m.timestamp(), Base: base, Fast: q.Fast}
	j.Next = m.schedule(prepareStep, q.Profile, j.Job, m.now.Add(j.interval()))
	f.Active, c.Work = j, j
	return m.saveFood(q.Profile, p, f, c), nil
}

// Prepare a frozen copy locally. Only an accepted offer can displace work.
func (m *timeline) replaceWork(op Operation, p profile) (changes, error) {
	q := op.Solo
	if p.Food == nil || p.Food.Active == nil || p.Food.Active.Job != q.Job || p.Food.Active.Activity == "gather" || p.Draft != nil {
		return changes{}, errors.New("нет прерываемой работы")
	}
	f := *p.Food
	j := *f.Active
	next, _ := utc(j.Next)
	started, _ := utc(j.Started)
	j.Next = ""
	f.Active = nil
	p.Food = &f
	p.Draft = &draft{j, next.Sub(m.now), m.now.Sub(started)}
	op.Choose = &choice{Lunch: q.Lunch, Profile: q.Profile, Offer: *q.Offer, Fast: &q.Fast, Portions: &q.Portions}
	d, err := m.choose(op, p)
	if err != nil {
		return changes{}, err
	}
	m.removeShiftDeadline(j.Job, prepareStep)
	d.Solo = &soloChange{Action: "replace", Draft: p.Draft}
	return d, nil
}
func (m *timeline) pauseBakery(i int, action string) (changes, error) {
	inv := &m.world.inventory
	b := inv.Bakeries[i]
	pause := action == "pause"
	if b.Paused == pause {
		return changes{}, errors.New("состояние уже установлено")
	}
	c := &soloChange{Action: action}
	d := changes{Solo: c}
	if pause {
		if group, ok := inv.Collections[b.ID]; ok && inv.Shifts[group.ID].Worker == "" {
			d = m.cancelCollection(group)
			d.Solo = c
			b = inv.Bakeries[i]
		}
		for _, s := range inv.Shifts {
			if s.Bakery == b.ID && s.Worker == "" {
				c.Released = append(c.Released, s)
			}
		}
		sort.Slice(c.Released, func(i, j int) bool { return c.Released[i].ID < c.Released[j].ID })
		for _, s := range c.Released {
			b.Grain += s.units()
			b.Cash += s.Cash
			b.WagesOnly += s.Targeted
			inv.ShiftObligations -= s.wage()
			m.removeShiftDeadline(s.ID, expirePlace)
			inv.commitShift(i, b, s, "expired")
		}
	}
	b.Paused = pause
	inv.Bakeries = slices.Clone(inv.Bakeries)
	inv.Bakeries[i] = b
	return d, nil
}
func (p profile) gathering() bool {
	return p.Food != nil && p.Food.Active != nil && p.Food.Active.Activity == "gather"
}
func (p *profile) clearPreparation() {
	if p.Draft != nil && p.Draft.Work.Activity == "" {
		p.Draft = nil
	}
}

// While a draftable activity runs, show private offers only.
// Their acceptance still requires an explicit replacement request.
func (inv inventory) replacementBoard(id string) []offer {
	p := inv.Profiles[id]
	if p.Food == nil || p.Food.Active == nil || p.gathering() || p.Draft != nil {
		return inv.board(id)
	}
	f := *p.Food
	f.Active = nil
	p.Food = &f
	inv.Profiles = maps.Clone(inv.Profiles)
	inv.Profiles[id] = p
	return slices.DeleteFunc(inv.board(id), func(o offer) bool { return o.Place == "" })
}
