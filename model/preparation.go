package model

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"sort"
	"strings"
	"time"
)

const (
	foodVersion = "FM-005/v1"
	prepareStep = "preparation"
	fastPeriod  = 2 * time.Second
	simpleLimit = 24
)

// Pointer counts distinguish an explicit zero from missing consent.
type prepareRequest struct {
	Profile  string `json:"profile"`
	Base     int    `json:"base"`
	Fast     *int   `json:"fast"`
	Portions *int   `json:"portions"`
}

// A delivery can contain several loaves. Its immutable intent and a
// one-based offset identify the same loaf in both consumption receipts.
type loaf struct {
	Delivery string `json:"delivery"`
	Index    int    `json:"index"`
}

type half struct {
	Loaf   loaf `json:"loaf"`
	Number int  `json:"number"`
}

type foodState struct {
	Elapsed time.Duration `json:"completed_time_ns"`
	Eaten   int           `json:"eaten"`
	Spent   int           `json:"spent"`
	Open    *loaf         `json:"open,omitempty"`
	Active  *preparation  `json:"active,omitempty"`
}

type preparation struct {
	Activity    string `json:"activity,omitempty"`
	Job         string `json:"job"`
	Started     string `json:"started"`
	Base        int    `json:"base"`
	Fast        int    `json:"fast_tens"`
	FastSteps   int    `json:"fast_steps"`
	NormalSteps int    `json:"normal_steps"`
	Automatic   int    `json:"automatic"`
	Touches     int    `json:"touches"`
	Next        string `json:"next,omitempty"`
}

type foodChange struct {
	Meal      *meal        `json:"meal,omitempty"`
	Profile   string       `json:"profile"`
	Opened    []loaf       `json:"opened,omitempty"`
	Used      []half       `json:"used,omitempty"`
	Remaining int          `json:"remaining"`
	Work      *preparation `json:"work,omitempty"`
	Credit    int          `json:"credit,omitempty"`
	Price     int          `json:"price"`
}

// Stock at home is fungible. Attribute withdrawals in delivery order,
// skipping repeats (no movements) and never including listed stock.
func (m *timeline) nextLoaves(id string, skip, count int) []loaf {
	var result []loaf
	if count == 0 {
		return nil
	}
	for _, row := range m.journal {
		c := row.Changes.Trial
		if n := row.Changes.Booking.delivery(id); n > 0 {
			c = &trialChange{Recipient: id, Delivered: n}
		}
		if x := row.Changes.Close; x != nil {
			c = &trialChange{Recipient: x.Profile, Delivered: x.Delivered}
		}
		if s := row.Changes.Sale; s != nil {
			c = &trialChange{Recipient: s.Recipient, Delivered: s.Delivered}
		}
		if c == nil || c.Recipient != id {
			continue
		}
		if skip >= c.Delivered {
			skip -= c.Delivered
			continue
		}
		for i := skip + 1; i <= c.Delivered; i++ {
			result = append(result, loaf{Delivery: row.Intent, Index: i})
			if len(result) == count {
				return result
			}
		}
		skip = 0
	}
	return result
}

func (m *timeline) saveFood(id string, p profile, f foodState, c *foodChange) changes {
	p.Food = &f
	profiles := maps.Clone(m.world.inventory.Profiles)
	profiles[id] = p
	m.world.inventory.Profiles = profiles
	c.Remaining = p.Satiety
	c.Price = p.roomPrice()
	return changes{Food: c}
}

func (m *timeline) food(op Operation, id string, p profile) (changes, error) {
	var f foodState
	if p.Food != nil {
		f = *p.Food
	}
	if f.Active != nil || p.Warehouse != nil && p.Warehouse.Active != nil || p.Trial != nil && p.Trial.Active != nil {
		return changes{}, errors.New("профиль уже занят")
	}
	c := &foodChange{Profile: id}
	needed := 1
	if r := op.Prepare; r != nil {
		if p.Draft != nil || p.PreparationUsed || p.Business != "" || p.Role != "worker" || p.Buyout >= buyoutLimit {
			return changes{}, errors.New("подготовка первого помещения недоступна")
		}
		base := 10
		if p.Buyout >= simpleLimit {
			base = 30
		}
		if r.Base != base || *r.Fast < 0 || *r.Fast > base/10 {
			return changes{}, errors.New("неверный объём подготовки или число ускорений")
		}
		needed = (max(0, *r.Fast-p.Satiety) + 1) / 2
		if *r.Portions != needed {
			return changes{}, errors.New("подтвердите точный расход порций")
		}
		job := &preparation{Job: op.Intent, Started: m.timestamp(), Base: base, Fast: *r.Fast}
		duration := time.Duration(job.Fast*5)*fastPeriod + time.Duration(base-job.Fast*10)*stepPeriod
		if m.now.Add(duration).Year() > 9999 {
			return changes{}, errors.New("срок подготовки за пределами UTC сценария")
		}
		c.Work = job
	} else if p.Satiety != 0 {
		return changes{}, errors.New("сначала используйте остаток сытости")
	}

	if p.Bread < needed {
		return changes{}, errors.New("не хватает хлеба дома")
	}
	c.Opened = m.nextLoaves(id, f.Eaten, needed)
	if len(c.Opened) != needed {
		return changes{}, errors.New("нет подтверждённой доставки хлеба")
	}

	// All checks precede the first movement. Each new portion opens only
	// after both halves of the previous one have been used.
	open := func(index int) {
		p.Bread--
		f.Eaten++
		f.Open = &c.Opened[index]
		p.Satiety = 2
	}
	if op.Eat != nil {
		open(0)
	} else {
		opened := 0
		for i := 0; i < c.Work.Fast; i++ {
			if p.Satiety == 0 {
				open(opened)
				opened++
			}
			c.Used = append(c.Used, half{Loaf: *f.Open, Number: 3 - p.Satiety})
			f.Spent++
			p.Satiety--
			if p.Satiety == 0 {
				f.Open = nil
			}
		}
		f.Active = c.Work
		c.Work.Next = m.schedule(prepareStep, id, op.Intent, m.now.Add(c.Work.interval()))
	}
	return m.saveFood(id, p, f, c), nil
}

func (j preparation) interval() time.Duration {
	if j.FastSteps < 5*j.Fast {
		return fastPeriod
	}
	return stepPeriod
}

func (m *timeline) prepareTouch(id string, p profile, t touch) (changes, error) {
	job := p.Food.Active
	if t.Job != job.Job {
		return changes{}, errors.New("нет такой активной подготовки")
	}
	if t.Number != job.Touches+1 {
		return changes{}, fmt.Errorf("ожидается касание %d", job.Touches+1)
	}
	return m.advancePreparation(id, p, t.Number), nil
}

func (m *timeline) advancePreparation(id string, p profile, number int) changes {
	f := *p.Food
	job := *f.Active
	prior := job.interval()
	if prior == fastPeriod {
		job.FastSteps++
	} else {
		job.NormalSteps++
	}
	if number == 0 {
		job.Automatic++
	} else {
		job.Touches = number
	}
	done := job.FastSteps == job.Fast*5 && job.NormalSteps == job.Base-job.Fast*10
	changeMode := prior != job.interval()
	// Manual steps preserve the current grid except at the two boundaries.
	if number != 0 && (done || changeMode) {
		m.pending = slices.DeleteFunc(m.pending, func(item scheduled) bool {
			d := item.Deadline
			return d != nil && d.Kind == prepareStep && d.Profile == id && d.Job == job.Job
		})
	}
	c := &foodChange{Profile: id, Work: &job}
	if done {
		start, _ := utc(job.Started)
		if job.Activity == "" {
			f.Elapsed += m.now.Sub(start)
		}
		job.Next = ""
		f.Active = nil
		switch job.Activity {
		case "gather":
			inv := &m.world.inventory
			i := inv.bakeryIndex(p.Business)
			inv.Bakeries = slices.Clone(inv.Bakeries)
			inv.Bakeries[i].Grain++
			d := m.saveFood(id, p, f, c)
			d.Solo = &soloChange{Action: "gather", Grain: 1}
			return d
		case "train":
			p.Exercises++
		default:
			p.Buyout++
			c.Credit = 1
		}
	} else {
		if number == 0 || changeMode {
			job.Next = m.schedule(prepareStep, id, job.Job, m.now.Add(job.interval()))
		}
		f.Active = &job
	}
	return m.saveFood(id, p, f, c)
}

func foodSummary(inv inventory) string {
	var ids []string
	for id, p := range inv.Profiles {
		if p.Role == "worker" && !p.PreparationUsed && p.Business == "" {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	var b strings.Builder
	for _, id := range ids {
		p := inv.Profiles[id]
		f := p.Food
		if f == nil {
			f = &foodState{}
		}
		fmt.Fprintf(&b, " Профиль %s. Съедено %d, расход сытости %d, остаток %d, зачёт %d, цена помещения %d.", id, f.Eaten, f.Spent, p.Satiety, p.Buyout, buyoutLimit-p.Buyout)
		fmt.Fprintf(&b, " Время завершённых подготовок %s.", f.Elapsed)
		if j := f.Active; j != nil {
			fmt.Fprintf(&b, " Следующее деление %s.", j.Next)
		}
	}
	return b.String()
}
