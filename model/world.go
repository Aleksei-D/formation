// Package model runs one in-memory world per scenario stream.
package model

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

type application struct {
	Profile string `json:"profile"`
	At      string `json:"at"`
}

type request struct {
	Rules        string        `json:"rules"`
	World        string        `json:"world"`
	Intent       string        `json:"intent"`
	At           string        `json:"at"`
	Applications []application `json:"applications"`
	Draw         []uint32      `json:"draw"`
}

type grant struct {
	Profile   string `json:"profile"`
	Bakery    string `json:"bakery"`
	WagesOnly int    `json:"wages_only"`
	Grain     int    `json:"grain"`
}

type receipt struct {
	ID        string   `json:"id"`
	Input     request  `json:"input"`
	Algorithm string   `json:"algorithm"`
	Winners   []string `json:"winners"`
	Grants    []grant  `json:"grants"`
}

type profile struct {
	Meal               *meal           `json:"meal,omitempty"`
	LastMeal           string          `json:"last_meal,omitempty"`
	Draft              *draft          `json:"draft,omitempty"`
	Exercises          int             `json:"exercises,omitempty"`
	Shift              string          `json:"shift,omitempty"`
	Food               *foodState      `json:"food,omitempty"`
	Trial              *trialState     `json:"trial,omitempty"`
	Joined             bool            `json:"joined,omitempty"`
	Role               string          `json:"role"`
	Away               bool            `json:"away"`
	Items              [4]string       `json:"items"`
	Wallet             int             `json:"wallet"`
	Bread              int             `json:"bread"`
	Satiety            int             `json:"satiety"`
	Experience         int             `json:"experience"`
	Buyout             int             `json:"buyout"`
	Goal               string          `json:"goal"`
	Business           string          `json:"business"`
	PreparationUsed    bool            `json:"preparation_used"`
	GrainRemaining     int             `json:"grain_purchases_remaining"`
	Warehouse          *warehouseState `json:"warehouse,omitempty"`
	WarehouseRemaining int             `json:"warehouse_starts_remaining"`
}

type bakery struct {
	Paused    bool   `json:"paused,omitempty"`
	ID        string `json:"id"`
	Owner     string `json:"owner"`
	WagesOnly int    `json:"wages_only"`
	Cash      int    `json:"cash"`
	Grain     int    `json:"grain"`
	Bread     int    `json:"bread"`
}

type sources struct {
	OpeningCoins   int `json:"opening_coins"`
	OpeningGrain   int `json:"opening_grain"`
	WarehouseCoins int `json:"warehouse_coins"`
	Withdrawals    int `json:"withdrawals"`
}

type inventory struct {
	Collections      map[string]collection `json:"collections,omitempty"`
	Shelf            map[string]shelfLot   `json:"shelf,omitempty"`
	Shifts           map[string]shift      `json:"shifts,omitempty"`
	Profiles         map[string]profile    `json:"profiles"`
	Bakeries         []bakery              `json:"bakeries"`
	Fund             int                   `json:"fund"`
	Reserved         int                   `json:"reserved_coins"`
	Bookings         int                   `json:"bookings"`
	ShiftObligations int                   `json:"shift_obligations"`
	Sources          sources               `json:"sources"`
}

type world struct {
	opening   *receipt
	inventory inventory
	attempts  map[intentKey]attempt
}

type intentKey struct{ world, intent string }

type attempt struct {
	input request
	err   error
}

func worker() profile {
	return profile{Role: "worker", Items: [4]string{"table", "bed", "frame", "book"}, GrainRemaining: grainLimit, WarehouseRemaining: warehouseLimit}
}

func validID(id string) bool {
	// encoding/json substitutes RuneError for unpaired UTF-16 surrogates.
	// Do not collapse distinct malformed IDs into a single profile.
	return id != "" && id == strings.TrimSpace(id) && !strings.ContainsRune(id, utf8.RuneError)
}

// Require exact UTC timestamps. Reject fractions Go would silently truncate.
func utc(value string) (time.Time, error) {
	t, err := time.Parse(time.RFC3339Nano, value)
	if err != nil || !strings.HasSuffix(value, "Z") || len(value) > len("2006-01-02T15:04:05.999999999Z") ||
		len(value) < 20 || value[13] != ':' || (len(value) > 20 && value[19] != '.') {
		return time.Time{}, fmt.Errorf("нужна метка UTC в формате RFC3339 с Z: %q", value)
	}
	return t, nil
}

func entrants(r request) ([]string, error) {
	at, err := utc(r.At)
	if err != nil {
		return nil, err
	}
	from := at.Add(-24 * time.Hour)
	seen := make(map[string]bool)
	ids := []string{}
	for _, a := range r.Applications {
		if !validID(a.Profile) {
			return nil, errors.New("некорректный ID профиля")
		}
		when, err := utc(a.At)
		if err != nil {
			return nil, err
		}
		if when.Before(from) || !when.Before(at) || seen[a.Profile] {
			continue
		}
		seen[a.Profile] = true
		ids = append(ids, a.Profile)
	}
	slices.Sort(ids)
	return ids, nil
}

// Each independent uniform 32-bit word is usable only within a complete
// multiple of the remaining pool size. Never fall back to clock randomness.
func draw(ids []string, words []uint32) ([]string, error) {
	if len(ids) <= 2 {
		return slices.Clone(ids), nil
	}
	pool := slices.Clone(ids)
	winners := make([]string, 0, 2)
	for _, word := range words {
		n := uint64(len(pool))
		const span = 1 << 32
		if uint64(word) >= span-span%n {
			continue
		}
		i := int(uint64(word) % n)
		winners = append(winners, pool[i])
		if len(winners) == 2 {
			return winners, nil
		}
		pool = slices.Delete(pool, i, i+1)
	}
	return nil, errors.New("недостаточно данных для жеребьёвки")
}

func (w *world) open(r request) error {
	if !validID(r.World) || !validID(r.Intent) {
		return errors.New("нужны ID мира и намерения")
	}
	key := intentKey{r.World, r.Intent}
	if prior, ok := w.attempts[key]; ok {
		prev := prior.input
		if prev.Rules != r.Rules || prev.At != r.At ||
			(prev.Applications == nil) != (r.Applications == nil) || (prev.Draw == nil) != (r.Draw == nil) ||
			!slices.Equal(prev.Applications, r.Applications) || !slices.Equal(prev.Draw, r.Draw) {
			return errors.New("содержание намерения изменено")
		}
		return prior.err
	}
	// A refused intent also has a stable outcome, independent of later openings.
	if w.attempts == nil {
		w.attempts = make(map[intentKey]attempt)
	}
	r.Applications = slices.Clone(r.Applications)
	r.Draw = slices.Clone(r.Draw)
	err := w.tryOpen(r)
	w.attempts[key] = attempt{input: r, err: err}
	return err
}

func (w *world) tryOpen(r request) error {
	if w.opening != nil {
		if w.opening.Input.World != r.World {
			return errors.New("другой мир в той же сессии")
		}
		return errors.New("мир уже открыт")
	}
	if r.Rules != "2.0-rc.8" {
		return errors.New("ожидается версия правил 2.0-rc.8")
	}
	if r.Applications == nil || r.Draw == nil {
		return errors.New("нужны массивы applications и draw")
	}
	ids, err := entrants(r)
	if err != nil {
		return err
	}
	winners, err := draw(ids, r.Draw)
	if err != nil {
		return err
	}

	// Build the opening off to the side. A non-nil receipt commits even a
	// zero-grant world. Its ID is scoped to this world.
	rec := &receipt{ID: r.Intent, Input: r, Algorithm: "sorted-rejection32-v1", Winners: winners, Grants: []grant{}}
	inv := inventory{Profiles: map[string]profile{}, Bakeries: []bakery{}}
	for _, id := range ids {
		inv.Profiles[id] = worker()
	}
	for i, id := range winners {
		g := grant{Profile: id, Bakery: fmt.Sprintf("bakery-%d", i+1), WagesOnly: 15, Grain: 3}
		rec.Grants = append(rec.Grants, g)
		p := inv.Profiles[id]
		p.Role, p.Business, p.PreparationUsed = "owner", g.Bakery, true
		inv.Profiles[id] = p
		inv.Bakeries = append(inv.Bakeries, bakery{ID: g.Bakery, Owner: id, WagesOnly: g.WagesOnly, Grain: g.Grain})
		inv.Sources.OpeningCoins += g.WagesOnly
		inv.Sources.OpeningGrain += g.Grain
	}
	w.opening, w.inventory = rec, inv
	return nil
}

// Presence changes are local observations, never a transfer of ownership.
func (w *world) presence(id string, away bool) error {
	if w.opening == nil {
		return errors.New("мир ещё не открыт")
	}
	if !validID(id) {
		return errors.New("некорректный ID профиля")
	}
	p, ok := w.inventory.Profiles[id]
	if !ok {
		if away {
			return errors.New("неизвестный профиль")
		}
		p = worker()
	}
	p.Away = away
	w.inventory.Profiles = maps.Clone(w.inventory.Profiles)
	w.inventory.Profiles[id] = p
	return nil
}
