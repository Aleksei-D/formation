package model

import (
	"errors"
	"maps"
	"slices"
)

const saleVersion = "FM-008/v1"

type saleRequest struct {
	Action   string `json:"action"`
	Profile  string `json:"profile"`
	Bakery   string `json:"bakery"`
	Lot      string `json:"lot,omitempty"`
	Version  uint64 `json:"version,omitempty"`
	Quantity int    `json:"quantity,omitempty"`
	Price    int    `json:"price,omitempty"`
	Total    *int   `json:"total,omitempty"`
	Balance  *int   `json:"balance,omitempty"`
}
type shelfLot struct {
	Bakery string `json:"bakery"`
	lot
}
type saleChange struct {
	Bakery    string `json:"bakery"`
	Lot       string `json:"lot,omitempty"`
	Offer     *lot   `json:"offer_after,omitempty"`
	Recipient string `json:"recipient,omitempty"`
	Delivered int    `json:"delivered,omitempty"`
	Payment   int    `json:"payment,omitempty"`
}

func (r saleRequest) valid() bool {
	if !validID(r.Profile) || !validID(r.Bakery) {
		return false
	}
	if r.Action == "buy" {
		return validID(r.Lot) && r.Version > 0 && r.Total != nil && r.Balance != nil
	}
	if r.Total != nil || r.Balance != nil {
		return false
	}
	switch r.Action {
	case "list", "home":
		return r.Lot == "" && r.Version == 0 && (r.Action == "list" || r.Price == 0)
	case "unlist", "reprice":
		return validID(r.Lot) && r.Version > 0 && r.Quantity == 0 && (r.Action == "reprice" || r.Price == 0)
	}
	return false
}
func (inv inventory) listed(id string) int {
	n := 0
	for _, l := range inv.Shelf {
		if l.Bakery == id {
			n += l.Quantity
		}
	}
	return n
}
func (inv *inventory) sell(op Operation, p profile) (changes, error) {
	r := *op.Sale
	i := inv.bakeryIndex(r.Bakery)
	if i < 0 {
		return changes{}, errors.New("нет пекарни")
	}
	b := inv.Bakeries[i]
	if (r.Action == "buy") == (r.Profile == b.Owner) {
		return changes{}, errors.New("проверьте права на лот")
	}
	c := &saleChange{Bakery: b.ID, Lot: r.Lot}
	switch r.Action {
	case "list", "home":
		if r.Quantity < 1 || r.Quantity > b.Bread-inv.listed(b.ID) {
			return changes{}, errors.New("мало свободного хлеба")
		}
		if r.Action == "list" {
			if !validPrice(r.Price) {
				return changes{}, errors.New("цена вне 1–999")
			}
			c.Lot, c.Offer = op.Intent, &lot{1, r.Quantity, r.Price}
		} else {
			c.Recipient, c.Delivered = r.Profile, r.Quantity
		}
	default:
		item, ok := inv.Shelf[r.Lot]
		if !ok || item.Bakery != b.ID || item.Version != r.Version {
			return changes{}, errors.New("лот изменился")
		}
		next := item.lot
		next.Version++
		switch r.Action {
		case "buy":
			if r.Quantity < 1 || r.Quantity > item.Quantity || r.Price != item.Price {
				return changes{}, errors.New("изменились цена или количество")
			}
			cost := r.Quantity * r.Price
			if p.Wallet < cost || *r.Total != cost || *r.Balance != p.Wallet-cost {
				return changes{}, errors.New("проверьте сумму и остаток")
			}
			c.Recipient, c.Delivered, c.Payment = r.Profile, r.Quantity, cost
			next.Quantity -= r.Quantity
		case "unlist":
			next.Quantity = 0
		case "reprice":
			if !validPrice(r.Price) || r.Price == item.Price {
				return changes{}, errors.New("нужна другая цена 1–999")
			}
			next.Price = r.Price
		}
		c.Offer = &next
	}
	if c.Offer != nil {
		inv.Shelf = maps.Clone(inv.Shelf)
		if inv.Shelf == nil {
			inv.Shelf = map[string]shelfLot{}
		}
		if c.Offer.Quantity == 0 {
			delete(inv.Shelf, c.Lot)
		} else {
			inv.Shelf[c.Lot] = shelfLot{b.ID, *c.Offer}
		}
	}
	if c.Delivered != 0 {
		p.Bread += c.Delivered
		p.Wallet -= c.Payment
		b.Bread -= c.Delivered
		b.Cash += c.Payment
		inv.Profiles = maps.Clone(inv.Profiles)
		inv.Profiles[r.Profile] = p
		inv.Bakeries = slices.Clone(inv.Bakeries)
		inv.Bakeries[i] = b
	}
	return changes{Sale: c}, nil
}
