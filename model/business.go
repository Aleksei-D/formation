package model

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"sort"
	"strings"
)

const businessVersion = "FM-006/v1"
const grainCapacity = 6

// A quote is echoed in full. Even a zero price and zero balance must
// be confirmed, so an omitted value can't authorize a free opening.
type openingQuote struct {
	Mode    string `json:"mode"`
	Price   *int   `json:"price"`
	Deposit *int   `json:"deposit"`
	Grain   *int   `json:"grain"`
	Unit    *int   `json:"unit"`
	Wage    *int   `json:"wage"`
	Balance *int   `json:"balance"`
}

type businessRequest struct {
	Profile  string        `json:"profile"`
	Bakery   string        `json:"bakery,omitempty"`
	Open     *openingQuote `json:"open,omitempty"`
	Deposit  *int          `json:"deposit,omitempty"`
	Withdraw *int          `json:"withdraw,omitempty"`
	Purchase *grainOrder   `json:"purchase,omitempty"`
}

type grainOrder struct {
	Quantity int `json:"quantity"`
	Price    int `json:"price"`
	Total    int `json:"total"`
}

func (r businessRequest) validate() error {
	actions := 0
	for _, v := range []bool{r.Open != nil, r.Deposit != nil, r.Withdraw != nil, r.Purchase != nil} {
		if v {
			actions++
		}
	}
	if actions != 1 || r.Open == nil && !validID(r.Bakery) || r.Open != nil && r.Bakery != "" {
		return errors.New("укажите одну операцию и адрес своей точки для действующего предприятия")
	}
	if q := r.Open; q != nil && (q.Price == nil || q.Deposit == nil || q.Grain == nil || q.Unit == nil || q.Wage == nil || q.Balance == nil) {
		return errors.New("требуется полное подтверждение открытия")
	}
	return nil
}

type businessChange struct {
	Profile   string `json:"profile"`
	Bakery    string `json:"bakery"`
	Mode      string `json:"mode,omitempty"`
	Room      int    `json:"room"`
	Transfer  int    `json:"to_cash"`
	Grain     int    `json:"grain"`
	Fund      int    `json:"fund"`
	Removed   int    `json:"removed"`
	Wallet    int    `json:"wallet"`
	Cash      int    `json:"cash"`
	TrialLeft int    `json:"trial_left"`
}

func trialLeft(p profile) int {
	if p.Trial == nil {
		return 0
	}
	n := p.Trial.Free
	for _, offer := range p.Trial.Lots {
		n += offer.Quantity
	}
	return n
}

func (p profile) roomPrice() int {
	if p.PreparationUsed {
		return buyoutLimit
	}
	return buyoutLimit - p.Buyout
}

func (q openingQuote) check(p profile) error {
	if p.Meal != nil && p.Meal.Choice == "plan" {
		return errors.New("дождитесь расчёта плана")
	}
	if p.Business != "" || p.Role != "worker" {
		return errors.New("предприятие уже открыто")
	}
	if p.Food != nil && p.Food.Active != nil || p.Trial != nil && p.Trial.Active != nil {
		return errors.New("дождитесь завершения подготовки или выпуска")
	}
	grain, wage := 0, 0
	switch q.Mode {
	case "room":
	case "grain":
		grain = 1
	case "hire":
		grain, wage = 1, *q.Wage
		if !validPrice(wage) {
			return errors.New("ставка вне 1–999")
		}
	default:
		return errors.New("неизвестный вариант открытия")
	}
	price := p.roomPrice()
	deposit := grain*grainPrice + wage
	if *q.Price != price || *q.Deposit != deposit || *q.Grain != grain || *q.Unit != grain*grainPrice || *q.Wage != wage {
		return errors.New("изменились условия открытия")
	}
	if p.Wallet < price+deposit {
		return errors.New("не хватает личных денег")
	}
	if *q.Balance != p.Wallet-price-deposit {
		return errors.New("изменился личный остаток")
	}
	return nil
}

func (m *timeline) business(op Operation, p profile) (changes, error) {
	r := *op.Business
	inv := &m.world.inventory
	b := bakery{Owner: r.Profile}
	index := len(inv.Bakeries)
	c := &businessChange{Profile: r.Profile, TrialLeft: trialLeft(p)}
	if q := r.Open; q != nil {
		if err := q.check(p); err != nil {
			return changes{}, err
		}
		p.clearPreparation()
		b.ID = "owned/" + op.Intent
		c.Mode, c.Room, c.Transfer, c.Grain = q.Mode, *q.Price, *q.Deposit, *q.Grain
		p.Role, p.Business, p.PreparationUsed = "owner", b.ID, true
	} else {
		if p.Role != "owner" || p.Business != r.Bakery {
			return changes{}, errors.New("нет доступа к кассе")
		}
		index = slices.IndexFunc(inv.Bakeries, func(other bakery) bool { return other.ID == r.Bakery && other.Owner == r.Profile })
		if index < 0 {
			return changes{}, errors.New("нет такой пекарни")
		}
		b = inv.Bakeries[index]
		switch {
		case r.Deposit != nil:
			if *r.Deposit <= 0 || *r.Deposit > p.Wallet {
				return changes{}, errors.New("нужна положительная сумма в пределах кошелька")
			}
			c.Transfer = *r.Deposit
		case r.Withdraw != nil:
			if *r.Withdraw <= 0 || *r.Withdraw > b.Cash {
				return changes{}, errors.New("нужна положительная сумма в пределах кассы")
			}
			c.Transfer = -*r.Withdraw
		case r.Purchase != nil:
			g := r.Purchase
			if g.Quantity < 1 || g.Quantity > grainLimit || g.Price != grainPrice || g.Total != g.Quantity*grainPrice {
				return changes{}, errors.New("проверьте количество и цену зерна")
			}
			c.Grain = g.Quantity
		}
	}
	p.Wallet -= c.Room + c.Transfer
	b.Cash += c.Transfer
	cost := c.Grain * grainPrice
	if c.Grain > p.GrainRemaining {
		return changes{}, errors.New("превышена квота зерна")
	}
	_, held, _ := inv.held(b.ID)
	if p.gathering() {
		held++
	}
	if c.Grain+b.Grain+held > grainCapacity {
		return changes{}, errors.New("нет места для зерна")
	}
	if b.Cash < cost {
		return changes{}, errors.New("не хватает денег в кассе")
	}
	release := m.now.Add(quotaPeriod)
	if c.Grain > 0 && release.Year() > 9999 {
		return changes{}, errors.New("срок квоты вне UTC сценария")
	}

	// Commit after all checks. The profile's quota follows it across the role
	// change. Each unit has its own release event even at the same instant.
	if c.Grain > 0 {
		s := trialState{Lots: map[string]lot{}}
		if p.Trial != nil {
			s = *p.Trial
		}
		s.Releases = slices.Clone(s.Releases)
		for i := 0; i < c.Grain; i++ {
			unit := fmt.Sprintf("%sgrain/%d/%s", internalPrefix, i, op.Intent)
			at := m.schedule(grainRelease, r.Profile, unit, release)
			s.Releases = append(s.Releases, slot{Job: unit, At: at})
		}
		p.Trial = &s
		p.GrainRemaining -= c.Grain
	}
	b.Cash -= cost
	b.Grain += c.Grain
	c.Fund = c.Room/2 + c.Grain*(grainPrice/2)
	c.Removed = c.Room + cost - c.Fund
	c.Wallet, c.Cash, c.Bakery = p.Wallet, b.Cash, b.ID
	inv.Fund += c.Fund
	inv.Sources.Withdrawals += c.Removed
	inv.Profiles = maps.Clone(inv.Profiles)
	inv.Profiles[r.Profile] = p
	inv.Bakeries = slices.Clone(inv.Bakeries)
	if index == len(inv.Bakeries) {
		inv.Bakeries = append(inv.Bakeries, b)
	} else {
		inv.Bakeries[index] = b
	}
	return changes{Business: c}, nil
}

func businessSummary(inv inventory) string {
	var text strings.Builder
	var ids []string
	for id, p := range inv.Profiles {
		if p.Role == "worker" && p.Business == "" {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	for _, id := range ids {
		p := inv.Profiles[id]
		price := p.roomPrice()
		fmt.Fprintf(&text, " Для %s в кошельке %d. Помещение %d, с зерном %d, с зерном и запасом на ставку 5 нужно %d. Доступно зерна по квоте %d.", id, p.Wallet, price, price+grainPrice, price+grainPrice+5, p.GrainRemaining)
	}
	for _, b := range inv.Bakeries {
		p := inv.Profiles[b.Owner]
		fmt.Fprintf(&text, " Пекарня %s. Лично у %s %d, касса %d, целевые средства %d, зерно %d, хлеб %d.", b.ID, b.Owner, p.Wallet, b.Cash, b.WagesOnly, b.Grain, b.Bread)
		if n := trialLeft(p); n > 0 {
			fmt.Fprintf(&text, " До найма разберите личную партию (%d).", n)
		}
	}
	return text.String()
}
