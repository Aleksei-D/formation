package model

import (
	"errors"
	"fmt"
	"maps"
)

type trialOps struct {
	Rent    *string      `json:"rent,omitempty"`
	List    *listing     `json:"list,omitempty"`
	Buy     *purchase    `json:"buy,omitempty"`
	Reprice *priceChange `json:"reprice,omitempty"`
	Unlist  *lotRef      `json:"unlist,omitempty"`
	Home    *portion     `json:"home,omitempty"`
}

type portion struct {
	Profile  string `json:"profile"`
	Batch    string `json:"batch"`
	Quantity int    `json:"quantity"`
}
type listing struct {
	portion
	Price int `json:"price"`
}
type lotRef struct {
	Profile string `json:"profile"`
	Lot     string `json:"lot"`
	Version uint64 `json:"version"`
}
type priceChange struct {
	lotRef
	Price int `json:"price"`
}
type purchase struct {
	lotRef
	Seller   string `json:"seller"`
	Price    int    `json:"price"`
	Quantity int    `json:"quantity"`
}

// Require exactly one variant. Financial bounds are checked on execution,
// so a refused trade, too, has a durable outcome for its intent.
func (o trialOps) command() (kind, id string, valid bool) {
	switch {
	case o.Rent != nil:
		return "rent", *o.Rent, o == (trialOps{Rent: o.Rent})
	case o.List != nil:
		return "list", o.List.Profile, o == (trialOps{List: o.List}) && validID(o.List.Batch)
	case o.Home != nil:
		return "home", o.Home.Profile, o == (trialOps{Home: o.Home}) && validID(o.Home.Batch)
	case o.Reprice != nil:
		return "reprice", o.Reprice.Profile, o == (trialOps{Reprice: o.Reprice}) && validID(o.Reprice.Lot)
	case o.Unlist != nil:
		return "unlist", o.Unlist.Profile, o == (trialOps{Unlist: o.Unlist}) && validID(o.Unlist.Lot)
	case o.Buy != nil:
		return "buy", o.Buy.Profile, o == (trialOps{Buy: o.Buy}) && validID(o.Buy.Lot) && validID(o.Buy.Seller)
	}
	return "", "", false
}

func validPrice(price int) bool { return price >= 1 && price <= 999 }

func (m *timeline) trial(op Operation, id string, p profile) (changes, error) {
	if op.Rent != nil {
		return m.rent(id, op.Intent, p, 0)
	}
	inv := &m.world.inventory
	if op.List == nil && op.Home == nil {
		return inv.changeLot(op.trialOps, id, p)
	}
	part := op.Home
	if op.List != nil {
		if !validPrice(op.List.Price) {
			return changes{}, errors.New("цена вне диапазона 1–999")
		}
		part = &op.List.portion
	}
	if p.Trial == nil || p.Trial.Batch != part.Batch || part.Quantity < 1 || part.Quantity > p.Trial.Free {
		return changes{}, errors.New("недостаточно свободных порций своей партии")
	}
	s := *p.Trial
	s.Free -= part.Quantity
	c := &trialChange{Profile: id, Batch: part.Batch, Free: -part.Quantity}
	if op.List != nil {
		offer := lot{Version: 1, Price: op.List.Price, Quantity: part.Quantity}
		s.Lots = maps.Clone(s.Lots)
		s.Lots[op.Intent] = offer
		c.Lot, c.Offer = op.Intent, &offer
	} else {
		p.Bread += part.Quantity
		c.Recipient, c.Delivered = id, part.Quantity
	}
	inv.saveTrial(id, p, s)
	return changes{Trial: c}, nil
}

func (inv *inventory) changeLot(op trialOps, id string, actor profile) (changes, error) {
	seller := id
	ref := op.Unlist
	if op.Buy != nil {
		seller = op.Buy.Seller
		if seller == id {
			return changes{}, errors.New("нельзя купить свой лот")
		}
		ref = &op.Buy.lotRef
	} else if op.Reprice != nil {
		ref = &op.Reprice.lotRef
	}

	owner := inv.Profiles[seller]
	if owner.Trial == nil {
		return changes{}, errors.New("у продавца нет партии")
	}
	s := *owner.Trial
	offer, ok := s.Lots[ref.Lot]
	if !ok {
		return changes{}, errors.New("нет открытого лота у продавца")
	}
	if offer.Version != ref.Version {
		return changes{}, errors.New("версия лота изменилась")
	}
	c := &trialChange{Profile: seller, Batch: s.Batch, Lot: ref.Lot}
	switch {
	case op.Buy != nil:
		b := op.Buy
		if b.Price != offer.Price {
			return changes{}, errors.New("подтвердите цену лота")
		}
		if b.Quantity < 1 || b.Quantity > offer.Quantity {
			return changes{}, errors.New("неверное количество порций")
		}
		cost := b.Price * b.Quantity
		if actor.Wallet < cost {
			return changes{}, errors.New("недостаточно монет")
		}
		actor.Wallet -= cost
		actor.Bread += b.Quantity
		owner.Wallet += cost
		s.Revenue += cost
		offer.Quantity -= b.Quantity
		c.Recipient, c.Delivered, c.Payment = id, b.Quantity, cost
	case op.Reprice != nil:
		if !validPrice(op.Reprice.Price) || offer.Price == op.Reprice.Price {
			return changes{}, errors.New("нужна новая цена 1–999")
		}
		offer.Price = op.Reprice.Price
	case op.Unlist != nil:
		c.Free = offer.Quantity
		s.Free += offer.Quantity
		offer.Quantity = 0
	}
	offer.Version++
	c.Offer = &offer
	s.Lots = maps.Clone(s.Lots)
	if offer.Quantity == 0 {
		delete(s.Lots, ref.Lot)
	} else {
		s.Lots[ref.Lot] = offer
	}
	inv.saveTrial(seller, owner, s)
	if op.Buy != nil {
		inv.Profiles[id] = actor
	}
	return changes{Trial: c}, nil
}

func trialSummary(journal []entry) string {
	var first *lot
	sold, revenue := 0, 0
	for _, row := range journal {
		if h := row.Changes.Booking; h != nil && h.Action == "deliver" {
			for _, o := range h.Orders {
				sold += o.Quantity
				revenue += o.Cost
			}
		}
		if s := row.Changes.Sale; s != nil && s.Payment > 0 {
			sold += s.Delivered
			revenue += s.Payment
		}
		c := row.Changes.Trial
		if c == nil {
			continue
		}
		if first == nil && row.Kind == "list" {
			first = c.Offer
		}
		if c.Payment > 0 {
			sold += c.Delivered
			revenue += c.Payment
		}
	}
	result := ""
	if first != nil {
		result = fmt.Sprintf(" Первый лот. Порций %d, возможная выручка %d.", first.Quantity, first.Price*first.Quantity)
		if first.Quantity == yieldBread && first.Price == 2 {
			result += " Одна продажа за 2 покрывает затраты. Все четыре дали бы 6 сверх затрат. Для сравнения, смена приносит 5."
		}
	}
	return result + fmt.Sprintf(" Всего продано порций %d, фактическая выручка %d.", sold, revenue)
}
