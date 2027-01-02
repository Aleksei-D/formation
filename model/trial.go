package model

import (
	"errors"
	"fmt"
	"maps"
	"slices"
)

const (
	trialVersion = "FM-004/v1"
	bakeStep     = "bake"
	grainRelease = "grain-release"
	grainLimit   = 3
	ovenFee      = 1
	grainPrice   = 1
	bakeTarget   = 40
	yieldBread   = 4
	buyoutLimit  = 39
)

type trialState struct {
	Active   *baking        `json:"active,omitempty"`
	Releases []slot         `json:"releases"`
	Batch    string         `json:"batch,omitempty"`
	Free     int            `json:"free"`
	Lots     map[string]lot `json:"lots"`
	Revenue  int            `json:"revenue"`
}

type baking struct {
	Fast     int    `json:"fast,omitempty"`
	Job      string `json:"job"`
	Grain    int    `json:"reserved_grain"`
	Progress int    `json:"progress"`
	Touches  int    `json:"touches"`
	Next     string `json:"next"`
}

// The owner and batch are the containing profile and trialState.Batch.
// Closed lots leave the inventory. Their final version stays in the receipt.
type lot struct {
	Version  uint64 `json:"version"`
	Quantity int    `json:"quantity"`
	Price    int    `json:"price"`
}

type trialChange struct {
	Profile   string `json:"profile"` // producer, also the seller for a purchase
	Batch     string `json:"batch"`
	Oven      int    `json:"oven_fee,omitempty"`
	Grain     int    `json:"grain_fee,omitempty"`
	Reserved  int    `json:"reserved_grain_delta,omitempty"`
	Released  bool   `json:"released,omitempty"`
	Touch     int    `json:"touch,omitempty"`
	Progress  int    `json:"progress,omitempty"`
	Produced  int    `json:"produced,omitempty"`
	Free      int    `json:"free_delta,omitempty"`
	Lot       string `json:"lot,omitempty"`
	Offer     *lot   `json:"offer_after,omitempty"`
	Recipient string `json:"recipient,omitempty"`
	Delivered int    `json:"delivered,omitempty"`
	Payment   int    `json:"payment,omitempty"`
}

func (inv *inventory) saveTrial(id string, p profile, s trialState) {
	p.Trial = &s
	p.GrainRemaining = grainLimit - len(s.Releases)
	inv.Profiles = maps.Clone(inv.Profiles)
	inv.Profiles[id] = p
}

func (m *timeline) rent(id, job string, p profile, fast int) (changes, error) {
	if p.Role != "worker" || p.Business != "" {
		return changes{}, errors.New("аренда только для рабочего без предприятия")
	}
	if p.Warehouse != nil && p.Warehouse.Active != nil {
		return changes{}, errors.New("профиль уже занят")
	}
	s := trialState{Lots: map[string]lot{}}
	if p.Trial != nil {
		s = *p.Trial
	}
	if s.Active != nil {
		return changes{}, errors.New("профиль уже занят")
	}
	if s.Free != 0 || len(s.Lots) != 0 {
		return changes{}, errors.New("осталась пробная партия")
	}
	if p.GrainRemaining == 0 {
		return changes{}, fmt.Errorf("квота зерна исчерпана до %s", s.Releases[0].At)
	}
	if p.Wallet < ovenFee+grainPrice {
		return changes{}, errors.New("не хватает на печь и зерно")
	}
	release := m.now.Add(quotaPeriod)
	if release.Year() > 9999 {
		return changes{}, errors.New("срок квоты за пределами UTC сценария")
	}

	inv := &m.world.inventory
	// Round the fund's share separately for each tariff (M19).
	for _, fee := range []int{ovenFee, grainPrice} {
		p.Wallet -= fee
		inv.Fund += fee / 2
		inv.Sources.Withdrawals += fee - fee/2
	}
	s.Batch = ""
	s.Active = &baking{Fast: fast, Job: job, Grain: 1, Next: m.schedule(bakeStep, id, job, m.now.Add(intervalAt(0, fast)))}
	at := m.schedule(grainRelease, id, job, release)
	s.Releases = append(slices.Clone(s.Releases), slot{Job: job, At: at})
	inv.saveTrial(id, p, s)
	return changes{Trial: &trialChange{Profile: id, Batch: job, Oven: ovenFee, Grain: grainPrice, Reserved: 1}}, nil
}

func (m *timeline) bakeTouch(id string, p profile, t touch) (changes, error) {
	active := p.Trial.Active
	if active.Job != t.Job {
		return changes{}, errors.New("нет такой активной работы у профиля")
	}
	if t.Number != active.Touches+1 {
		return changes{}, fmt.Errorf("ожидается касание %d", active.Touches+1)
	}
	return m.bake(id, p, t.Number), nil
}

func (m *timeline) bake(id string, p profile, number int) changes {
	s := *p.Trial
	job := *s.Active
	prior := intervalAt(job.Progress, job.Fast)
	job.Progress += stepAt(job.Progress, job.Fast)
	c := &trialChange{Profile: id, Batch: job.Job, Progress: job.Progress, Touch: number}
	if job.Progress == bakeTarget {
		if number != 0 {
			m.pending = slices.DeleteFunc(m.pending, func(item scheduled) bool {
				d := item.Deadline
				return d != nil && d.Kind == bakeStep && d.Job == job.Job
			})
		}
		s.Active = nil
		s.Batch, s.Free = job.Job, yieldBread
		c.Reserved, c.Produced, c.Free = -job.Grain, yieldBread, yieldBread
		p.Experience++
		if !p.PreparationUsed && p.Buyout < buyoutLimit {
			p.Buyout++
			if p.Buyout == buyoutLimit {
				p.clearPreparation()
			}
		}
	} else {
		period := intervalAt(job.Progress, job.Fast)
		if number == 0 || period != prior {
			if number != 0 {
				m.removeShiftDeadline(job.Job, bakeStep)
			}
			job.Next = m.schedule(bakeStep, id, job.Job, m.now.Add(period))
		}
		if number != 0 {
			job.Touches = number
		}
		s.Active = &job
	}
	m.world.inventory.saveTrial(id, p, s)
	return changes{Trial: c}
}

func (m *timeline) trialDeadline(item scheduled, p profile) {
	d := item.Deadline
	if p.Trial == nil {
		return
	}
	s := *p.Trial
	switch d.Kind {
	case bakeStep:
		if s.Active == nil || s.Active.Job != d.Job || s.Active.Next != d.At {
			return
		}
		m.recordDeadline(item, m.bake(d.Profile, p, 0))
	case grainRelease:
		if len(s.Releases) == 0 || s.Releases[0] != (slot{Job: d.Job, At: d.At}) {
			return
		}
		s.Releases = s.Releases[1:]
		m.world.inventory.saveTrial(d.Profile, p, s)
		m.recordDeadline(item, changes{Trial: &trialChange{Profile: d.Profile, Batch: d.Job, Released: true}})
	}
}
