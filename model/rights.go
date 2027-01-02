package model

import (
	"errors"
	"maps"
	"slices"
)

const rightsVersion = "FM-010/v1"

type closeRequest struct {
	Profile     string `json:"profile"`
	Bakery      string `json:"bakery"`
	Refund      *int   `json:"refund"`
	Remove      *int   `json:"remove"`
	Grain       *int   `json:"grain"`
	Bread       *int   `json:"bread"`
	Destination string `json:"destination"`
}

func (q closeRequest) valid() bool {
	return validID(q.Profile) && validID(q.Bakery) && q.Refund != nil && q.Remove != nil && q.Grain != nil && q.Bread != nil && (q.Destination == "home" || q.Destination == "discard")
}

type closeChange struct {
	Profile   string `json:"profile"`
	Bakery    string `json:"bakery"`
	Refund    int    `json:"refund"`
	Removed   int    `json:"removed"`
	Grain     int    `json:"discarded_grain"`
	Bread     int    `json:"discarded_bread"`
	Delivered int    `json:"delivered"`
	Price     int    `json:"next_price"`
}

func (inv *inventory) closeBakery(q closeRequest, p profile) (changes, error) {
	i := inv.bakeryIndex(q.Bakery)
	if i < 0 || p.Business != q.Bakery || inv.Bakeries[i].Owner != q.Profile {
		return changes{}, errors.New("нет права закрыть пекарню")
	}
	b := inv.Bakeries[i]
	if _, ok := inv.Collections[b.ID]; ok {
		return changes{}, errors.New("сначала завершите сбор")
	}
	if n, _, _ := inv.held(b.ID); p.gathering() || n > 0 || inv.listed(b.ID) != 0 {
		return changes{}, errors.New("сначала освободите места и снимите лоты")
	}
	if b.Cash != *q.Refund || b.WagesOnly != *q.Remove || b.Grain != *q.Grain || b.Bread != *q.Bread {
		return changes{}, errors.New("подтвердите точные остатки")
	}
	c := &closeChange{Profile: q.Profile, Bakery: b.ID, Refund: b.Cash, Removed: b.WagesOnly, Grain: b.Grain, Price: buyoutLimit}
	if q.Destination == "home" {
		c.Delivered = b.Bread
		p.Bread += b.Bread
	} else {
		c.Bread = b.Bread
	}
	p.Role, p.Business = "worker", ""
	p.Wallet += b.Cash
	inv.Profiles = maps.Clone(inv.Profiles)
	inv.Profiles[q.Profile] = p
	inv.Bakeries = slices.Delete(slices.Clone(inv.Bakeries), i, i+1)
	inv.Sources.Withdrawals += c.Removed
	return changes{Close: c}, nil
}
