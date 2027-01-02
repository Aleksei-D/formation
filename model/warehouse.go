package model

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"
)

const (
	warehouseVersion = "FM-003/v1"
	warehouseLimit   = 6
	stepPeriod       = 6 * time.Second
	workTarget       = 10
	quotaPeriod      = 24 * time.Hour
	internalPrefix   = "@warehouse/"
	autoStep         = "automatic"
	releaseSlot      = "release"
)

type touch struct {
	Profile string `json:"profile"`
	Job     string `json:"job"`
	Number  int    `json:"number"`
}

type warehouseState struct {
	Active   *order `json:"active,omitempty"`
	Releases []slot `json:"releases"`
}

type slot struct {
	Job string `json:"job"`
	At  string `json:"at"`
}

type order struct {
	Fast     bool   `json:"fast,omitempty"`
	Job      string `json:"job"`
	Source   string `json:"source"`
	Progress int    `json:"progress"`
	Touches  int    `json:"touches"`
	Next     string `json:"next"`
}

type workChange struct {
	Meal     *meal  `json:"meal,omitempty"`
	Profile  string `json:"profile"`
	Job      string `json:"job"`
	Source   string `json:"source,omitempty"`
	Reserved int    `json:"reserved_delta,omitempty"`
	Paid     int    `json:"paid,omitempty"`
	Progress int    `json:"progress,omitempty"`
	Touch    int    `json:"touch,omitempty"`
	Released bool   `json:"released,omitempty"`
}

type workDeadline struct {
	ID      string `json:"id"`
	At      string `json:"at"`
	Kind    string `json:"kind"`
	Profile string `json:"profile"`
	Job     string `json:"job"`
}

// Called only during execution. The pending suffix is already sorted.
// Deadlines share the registration sequence, not the client's intent space.
func (m *timeline) schedule(kind, id, job string, when time.Time) string {
	m.serial++
	d := &workDeadline{ID: fmt.Sprintf("%s%d", internalPrefix, m.serial), At: when.Format(time.RFC3339Nano), Kind: kind, Profile: id, Job: job}
	item := scheduled{Registration: m.serial, Deadline: d, when: when}
	i, _ := slices.BinarySearchFunc(m.pending, item, compareEvents)
	m.pending = slices.Insert(m.pending, i, item)
	return d.At
}

// Never modify slices, orders or maps reachable from a journal entry.
func (inv *inventory) saveWork(id string, p profile, w warehouseState) {
	p.Warehouse = &w
	p.WarehouseRemaining = warehouseLimit - len(w.Releases)
	inv.Profiles = maps.Clone(inv.Profiles)
	inv.Profiles[id] = p
}

func (m *timeline) work(op Operation) (changes, error) {
	id := op.profileID()
	inv := &m.world.inventory
	if m.world.opening == nil {
		return changes{}, errors.New("мир ещё не открыт")
	}
	p, ok := inv.Profiles[id]
	if !ok {
		return changes{}, errors.New("неизвестный профиль")
	}
	if !p.Joined || p.Away {
		return changes{}, errors.New("нужен вход профиля")
	}
	if op.Choose != nil {
		return m.choose(op, p)
	}
	if op.Sale != nil {
		return inv.sell(op, p)
	}
	if op.Close != nil {
		return inv.closeBakery(*op.Close, p)
	}
	if op.Booking != nil {
		return m.booking(op, p)
	}
	if op.Solo != nil {
		return m.solo(op, p)
	}
	if op.Hire != nil {
		return m.hire(op, p)
	}
	if p.Shift != "" {
		if op.Touch != nil {
			return m.shiftTouch(p, *op.Touch)
		}
		if op.Rent != nil || op.Start != nil || op.Eat != nil || op.Prepare != nil {
			return changes{}, errors.New("профиль уже занят")
		}
	}
	if op.Business != nil {
		return m.business(op, p)
	}
	if op.Eat != nil || op.Prepare != nil {
		return m.food(op, id, p)
	}
	if p.Food != nil && p.Food.Active != nil {
		if op.Start != nil || op.Rent != nil {
			return changes{}, errors.New("профиль уже занят")
		}
		if op.Touch != nil {
			return m.prepareTouch(id, p, *op.Touch)
		}
	}
	if op.trialOps != (trialOps{}) {
		return m.trial(op, id, p)
	}
	if p.Trial != nil && p.Trial.Active != nil {
		if op.Touch == nil {
			return changes{}, errors.New("профиль уже занят")
		}
		return m.bakeTouch(id, p, *op.Touch)
	}
	return m.warehouseAction(op, id, p, false)
}
func (m *timeline) startWarehouse(job, id string, p profile, fast bool) (changes, error) {
	return m.warehouseAction(Operation{Intent: job, Start: &id}, id, p, fast)
}
func (m *timeline) warehouseAction(op Operation, id string, p profile, fast bool) (changes, error) {
	inv := &m.world.inventory
	var w warehouseState
	if p.Warehouse != nil {
		w = *p.Warehouse
	}
	if t := op.Touch; t != nil {
		if w.Active == nil || w.Active.Job != t.Job {
			return changes{}, errors.New("нет такой активной работы у профиля")
		}
		if t.Number != w.Active.Touches+1 {
			return changes{}, fmt.Errorf("ожидается касание %d", w.Active.Touches+1)
		}
		return changes{Work: m.progress(id, p, w, t.Number)}, nil
	}
	if len(w.Releases) == warehouseLimit {
		return changes{}, fmt.Errorf("квота исчерпана до %s", w.Releases[0].At)
	}
	if w.Active != nil {
		return changes{}, errors.New("профиль уже занят")
	}
	release := m.now.Add(quotaPeriod)
	if release.Year() > 9999 {
		return changes{}, errors.New("срок квоты за пределами UTC сценария")
	}

	// All refusals precede the reservation, quota charge and both deadlines.
	source := "fund"
	if inv.Fund > 0 {
		inv.Fund--
	} else {
		source = "emission"
		inv.Sources.WarehouseCoins++
	}
	inv.Reserved++
	job := op.Intent
	period := stepPeriod
	if fast {
		period = fastPeriod
	}
	w.Active = &order{Fast: fast, Job: job, Source: source, Next: m.schedule(autoStep, id, job, m.now.Add(period))}
	at := m.schedule(releaseSlot, id, job, release)
	w.Releases = append(slices.Clone(w.Releases), slot{Job: job, At: at})
	inv.saveWork(id, p, w)
	return changes{Work: &workChange{Profile: id, Job: job, Source: source, Reserved: 1}}, nil
}

// A manual step leaves the automatic grid intact. Only the final step
// transfers the reserved coin, as part of that same version change.
func (m *timeline) progress(id string, p profile, w warehouseState, number int) *workChange {
	inv := &m.world.inventory
	job := *w.Active
	period := stepPeriod
	job.Progress++
	if job.Fast {
		job.Progress++
		period = fastPeriod
	}
	change := &workChange{Profile: id, Job: job.Job, Progress: job.Progress, Touch: number}
	if job.Progress == workTarget {
		if number != 0 {
			m.pending = slices.DeleteFunc(m.pending, func(item scheduled) bool {
				d := item.Deadline
				return d != nil && d.Kind == autoStep && d.Job == job.Job
			})
		}
		inv.Reserved--
		p.Wallet++
		change.Meal = p.settleMeal(m.timestamp())
		m.paid++
		change.Reserved, change.Paid = -1, 1
		w.Active = nil
	} else {
		if number == 0 {
			job.Next = m.schedule(autoStep, id, job.Job, m.now.Add(period))
		} else {
			job.Touches = number
		}
		w.Active = &job
	}
	inv.saveWork(id, p, w)
	return change
}

func (m *timeline) executeDeadline(item scheduled) {
	d := item.Deadline
	inv := &m.world.inventory
	p := inv.Profiles[d.Profile]
	if d.At != m.timestamp() {
		return
	}
	if d.Kind == collectionDue {
		if c, ok := inv.Collections[d.Profile]; ok && c.ID == d.Job && c.Due == d.At {
			m.recordDeadline(item, m.cancelCollection(c))
		}
		return
	}
	if d.Kind == shiftStep || d.Kind == expirePlace {
		m.shiftDeadline(item)
		return
	}
	if d.Kind == prepareStep {
		if p.Food != nil && p.Food.Active != nil && p.Food.Active.Job == d.Job && p.Food.Active.Next == d.At {
			m.recordDeadline(item, m.advancePreparation(d.Profile, p, 0))
		}
		return
	}
	if d.Kind == bakeStep || d.Kind == grainRelease {
		m.trialDeadline(item, p)
		return
	}
	if p.Warehouse == nil {
		return
	}
	w := *p.Warehouse
	var delta *workChange
	switch d.Kind {
	case autoStep:
		if w.Active == nil || w.Active.Job != d.Job || w.Active.Next != d.At {
			return
		}
		delta = m.progress(d.Profile, p, w, 0)
	case releaseSlot:
		if len(w.Releases) == 0 || w.Releases[0] != (slot{Job: d.Job, At: d.At}) {
			return
		}
		w.Releases = w.Releases[1:]
		inv.saveWork(d.Profile, p, w)
		delta = &workChange{Profile: d.Profile, Job: d.Job, Released: true}
	default:
		return
	}
	m.recordDeadline(item, changes{Work: delta})
}
func (m *timeline) recordDeadline(item scheduled, delta changes) {
	d := item.Deadline
	m.version++
	pos := len(m.journal) + 1
	m.journal = append(m.journal, entry{Position: pos, Registration: item.Registration, At: d.At, Kind: d.Kind, ID: d.ID, Intent: d.ID,
		Before: m.version - 1, After: m.version, Status: "accepted", Changes: delta, Inventory: m.world.inventory})
	m.receipts = append(m.receipts, outcome{ID: d.ID, Position: pos, State: m.version, Status: "accepted", Work: delta.Work, Trial: delta.Trial, Food: delta.Food, Solo: delta.Solo, Booking: delta.Booking, Close: delta.Close, Sale: delta.Sale, Shift: delta.Shift})
}
