package model

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"unicode/utf8"
)

const scenarioVersion = "FM-002/v1"

type scenario struct {
	Version string   `json:"version"`
	Rules   string   `json:"rules"`
	World   string   `json:"world"`
	Initial string   `json:"initial"`
	Actions []action `json:"actions"`
}

type action struct {
	Advance  *string `json:"advance,omitempty"`
	Register *event  `json:"register,omitempty"`
}

type event struct {
	ID string `json:"id"`
	At string `json:"at"`
	Operation
}

// Operation is the immutable intent. Delivery ID and time are deliberately
// outside it. An opening keeps its own original application cutoff.
type Operation struct {
	Solo    *soloRequest    `json:"solo,omitempty"`
	Booking *bookingRequest `json:"booking,omitempty"`
	Close   *closeRequest   `json:"close,omitempty"`
	Choose  *choice         `json:"choose,omitempty"`
	Sale    *saleRequest    `json:"sale,omitempty"`
	Hire    *hiring         `json:"hire,omitempty"`
	trialOps
	Business *businessRequest `json:"business,omitempty"`
	Eat      *string          `json:"eat,omitempty"`
	Prepare  *prepareRequest  `json:"prepare,omitempty"`
	Start    *string          `json:"start,omitempty"`
	Touch    *touch           `json:"touch,omitempty"`
	Intent   string           `json:"intent"`
	Expected *uint64          `json:"expected,omitempty"`
	Open     *openingData     `json:"open,omitempty"`
	Join     *string          `json:"join,omitempty"`
	Leave    *string          `json:"leave,omitempty"`
}

type openingData struct {
	At           string        `json:"at"`
	Applications []application `json:"applications"`
	Draw         []uint32      `json:"draw"`
}

func (op Operation) kind() string {
	if op.Solo != nil {
		return "solo"
	}
	if op.Booking != nil {
		return "booking"
	}
	if op.Close != nil {
		return "close"
	}
	if op.Choose != nil {
		return "choose"
	}
	if op.Sale != nil {
		return "sale"
	}
	switch {
	case op.Hire != nil:
		return "hire"
	case op.Business != nil:
		return "business"
	case op.Eat != nil:
		return "eat"
	case op.Prepare != nil:
		return "prepare"
	case op.Start != nil:
		return "start"
	case op.Touch != nil:
		return "touch"
	case op.Open != nil:
		return "open"
	case op.Join != nil:
		return "join"
	case op.Leave != nil:
		return "leave"
	default:
		kind, _, _ := op.command()
		return kind
	}
}

func (op Operation) validate() error {
	if r := op.Solo; r != nil {
		if !validID(op.Intent) || op != (Operation{Solo: r, Intent: op.Intent, Expected: op.Expected}) || op.Expected == nil || !(r.valid()) {
			return errors.New("проверьте реквизиты solo")
		}
		return nil
	}
	if r := op.Booking; r != nil {
		if !validID(op.Intent) || op != (Operation{Booking: r, Intent: op.Intent, Expected: op.Expected}) || op.Expected == nil || !(r.valid()) {
			return errors.New("проверьте реквизиты booking")
		}
		return nil
	}
	if r := op.Close; r != nil {
		if !validID(op.Intent) || op != (Operation{Close: r, Intent: op.Intent, Expected: op.Expected}) || op.Expected == nil || !(r.valid()) {
			return errors.New("проверьте реквизиты close")
		}
		return nil
	}
	if q := op.Choose; q != nil {
		if !validID(op.Intent) || op != (Operation{Choose: q, Intent: op.Intent, Expected: op.Expected}) || op.Expected == nil || !validID(q.Profile) || q.Fast == nil || q.Portions == nil {
			return errors.New("проверьте выбор работы")
		}
		return nil
	}
	if r := op.Sale; r != nil {
		if !validID(op.Intent) || op != (Operation{Sale: r, Intent: op.Intent, Expected: op.Expected}) || op.Expected == nil || !(r.valid()) {
			return errors.New("проверьте реквизиты sale")
		}
		return nil
	}
	if !validID(op.Intent) {
		return errors.New("нужен номер намерения")
	}
	if h := op.Hire; h != nil {
		if (h.Pair || h.Price != nil) && h.Action != "post" || h.Price != nil && !validPrice(*h.Price) {
			return errors.New("проверьте параметры публикации")
		}
		if op != (Operation{Hire: h, Intent: op.Intent, Expected: op.Expected}) || op.Expected == nil || !validID(h.Profile) || !validID(h.Bakery) || !(h.Action == "post" && h.Place == "" || h.Action == "take" && validID(h.Place)) {
			return errors.New("нужна одна команда найма с условиями")
		}
		return nil
	}
	if b := op.Business; b != nil {
		if op != (Operation{Business: b, Intent: op.Intent, Expected: op.Expected}) || op.Expected == nil || !validID(b.Profile) {
			return errors.New("нужна одна команда предприятия с профилем и версией")
		}
		return b.validate()
	}
	if op.Eat != nil || op.Prepare != nil {
		if op.Eat != nil && op.Prepare != nil || op.trialOps != (trialOps{}) || op.Open != nil || op.Join != nil || op.Leave != nil || op.Start != nil || op.Touch != nil || op.Expected == nil || !validID(op.profileID()) {
			return errors.New("нужна одна команда еды или подготовки с профилем и версией")
		}
		if r := op.Prepare; r != nil && (r.Fast == nil || r.Portions == nil) {
			return errors.New("подтвердите число ускорений и новых порций")
		}
		return nil
	}
	if kind, profile, valid := op.command(); kind != "" {
		if !valid || !validID(profile) || op.Expected == nil || op.Start != nil || op.Touch != nil || op.Open != nil || op.Join != nil || op.Leave != nil {
			return errors.New("нужна одна команда пробной партии с профилем, реквизитами и версией")
		}
		return nil
	}
	if op.Start != nil || op.Touch != nil {
		if op.Start != nil && op.Touch != nil || op.Open != nil || op.Join != nil || op.Leave != nil || op.Expected == nil || !validID(op.profileID()) {
			return errors.New("нужна одна команда склада с профилем и версией")
		}
		if t := op.Touch; t != nil && (!validID(t.Job) || t.Number < 1) {
			return errors.New("нужны номер работы и положительный номер касания")
		}
		return nil
	}
	if op.Open != nil {
		if op.Expected != nil || op.Join != nil || op.Leave != nil || op.Open.Applications == nil || op.Open.Draw == nil {
			return errors.New("для срока открытия нужны только open с applications и draw")
		}
		_, err := utc(op.Open.At)
		return err
	}
	if (op.Join == nil) == (op.Leave == nil) || op.Expected == nil {
		return errors.New("нужны одна команда join или leave и ожидаемая версия")
	}
	if !validID(op.profileID()) {
		return errors.New("некорректный ID профиля")
	}
	return nil
}

func (op Operation) profileID() string {
	if op.Solo != nil {
		return op.Solo.Profile
	}
	if op.Booking != nil {
		return op.Booking.Profile
	}
	if op.Close != nil {
		return op.Close.Profile
	}
	if op.Choose != nil {
		return op.Choose.Profile
	}
	if op.Sale != nil {
		return op.Sale.Profile
	}
	if op.Hire != nil {
		return op.Hire.Profile
	}
	if op.Business != nil {
		return op.Business.Profile
	}
	if op.Eat != nil {
		return *op.Eat
	}
	if op.Prepare != nil {
		return op.Prepare.Profile
	}
	if op.Start != nil {
		return *op.Start
	}
	if op.Touch != nil {
		return op.Touch.Profile
	}
	if op.Join != nil {
		return *op.Join
	}
	if op.Leave != nil {
		return *op.Leave
	}
	_, id, _ := op.command()
	return id
}

type actionResult struct {
	Step    int    `json:"step"`
	Clock   string `json:"clock"`
	Version uint64 `json:"state"`
	Status  string `json:"status"`
	Error   string `json:"error,omitempty"`
}

type scenarioResult struct {
	Hints     map[string]string  `json:"hints,omitempty"`
	Board     map[string][]offer `json:"board,omitempty"`
	Version   string             `json:"version"`
	Input     scenario           `json:"input"`
	Clock     string             `json:"clock"`
	State     uint64             `json:"state"`
	Actions   []actionResult     `json:"actions"`
	Queue     []scheduled        `json:"queue"`
	Journal   []entry            `json:"journal"`
	Receipts  []outcome          `json:"receipts"`
	Inventory inventory          `json:"inventory"`
	Summary   string             `json:"summary"`
}

func simulate(in scenario) (scenarioResult, error) {
	withMeals := in.Version == mealVersion
	withSolo := withMeals || in.Version == soloVersion
	withBooking := withSolo || in.Version == bookingVersion
	withPair := withBooking || in.Version == pairVersion
	withClose := withPair || in.Version == rightsVersion
	withExchange := withClose || in.Version == exchangeVersion
	withSale := withExchange || in.Version == saleVersion
	withHire := withSale || in.Version == hireVersion
	withBusiness := withHire || in.Version == businessVersion
	withFood := withBusiness || in.Version == foodVersion
	withTrial := withFood || in.Version == trialVersion
	if (in.Version != scenarioVersion && in.Version != warehouseVersion && !withTrial) || in.Rules != "2.0-rc.8" || !validID(in.World) || in.Actions == nil {
		return scenarioResult{}, errors.New("нужен формат FM-002/v1–FM-016/v1, правила 2.0-rc.8, ID мира и действия")
	}
	now, err := utc(in.Initial)
	if err != nil {
		return scenarioResult{}, err
	}
	m := newTimeline(now, in.World, in.Rules)
	m.exchange = withExchange
	m.warehouse = in.Version != scenarioVersion
	results := make([]actionResult, 0, len(in.Actions))
	for i, a := range in.Actions {
		if e := a.Register; !withMeals && e != nil && (e.Choose != nil && e.Choose.Lunch != "" || e.Solo != nil && (e.Solo.Lunch != "" || e.Solo.Action == "rent")) {
			return scenarioResult{}, errors.New("нужна версия с обедом")
		}
		if !withSolo && a.Register != nil && a.Register.Solo != nil {
			return scenarioResult{}, errors.New("нужна версия с solo")
		}
		if !withBooking && a.Register != nil && a.Register.Booking != nil {
			return scenarioResult{}, errors.New("нужна версия с booking")
		}
		if e := a.Register; e != nil && e.Hire != nil && !withPair && (e.Hire.Pair || e.Hire.Price != nil) {
			return scenarioResult{}, errors.New("нужна версия с публикацией")
		}
		if !withClose && a.Register != nil && a.Register.Close != nil {
			return scenarioResult{}, errors.New("нужна версия с close")
		}
		if e := a.Register; !withExchange && e != nil && (e.Choose != nil || e.Hire != nil && e.Hire.Long) {
			return scenarioResult{}, errors.New("нужна версия с биржей")
		}
		if !withSale && a.Register != nil && a.Register.Sale != nil {
			return scenarioResult{}, errors.New("нужна версия с sale")
		}
		if !withHire && a.Register != nil && a.Register.Hire != nil {
			return scenarioResult{}, errors.New("наём требует FM-007/v1")
		}
		if e := a.Register; e != nil && !withBusiness && e.Business != nil {
			return scenarioResult{}, errors.New("предприятие требует FM-006/v1")
		}
		if e := a.Register; e != nil && !withFood && (e.Eat != nil || e.Prepare != nil) {
			return scenarioResult{}, errors.New("еда и подготовка требуют FM-005/v1")
		}
		if a.Register != nil && !withTrial && a.Register.trialOps != (trialOps{}) {
			return scenarioResult{}, errors.New("пробная партия требует FM-004/v1")
		}
		if a.Register != nil && in.Version == scenarioVersion && (a.Register.Start != nil || a.Register.Touch != nil) {
			return scenarioResult{}, errors.New("склад требует FM-003/v1")
		}
		var status string
		var err error
		switch {
		case a.Advance != nil && a.Register == nil:
			status = "advanced"
			err = m.advance(*a.Advance)
		case a.Register != nil && a.Advance == nil:
			status, err = m.register(*a.Register)
		default:
			err = errors.New("нужно одно действие register или advance")
		}
		r := actionResult{Step: i + 1, Clock: m.timestamp(), Version: m.version, Status: status}
		if err != nil {
			r.Status = "rejected"
			r.Error = err.Error()
		}
		results = append(results, r)
	}
	m.order()
	inv := m.world.inventory
	openingLabel := ", на зарплаты"
	if withBusiness {
		openingLabel = ". При открытии мира выдано на зарплаты"
	}
	out := scenarioResult{
		Version: in.Version, Input: in, Clock: m.timestamp(), State: m.version, Actions: results,
		Queue: m.pending, Journal: m.journal, Receipts: m.receipts, Inventory: inv,
		Summary: fmt.Sprintf("Мир %s. Время %s, событий %d, в очереди %d, пекарен %d%s %d монет, зерна %d.",
			in.World, m.timestamp(), len(m.journal), len(m.pending), len(inv.Bakeries), openingLabel, inv.Sources.OpeningCoins, inv.Sources.OpeningGrain),
	}
	if m.warehouse {
		out.Summary += fmt.Sprintf(" Склад. Фонд %d, резерв %d, выпущено %d, выплачено %d.", inv.Fund, inv.Reserved, inv.Sources.WarehouseCoins, m.paid)
	}
	if withTrial {
		out.Summary += trialSummary(m.journal)
	}
	if withFood {
		out.Summary += foodSummary(inv)
	}
	if withBusiness {
		out.Summary += businessSummary(inv)
		if withHire {
			out.Summary += fmt.Sprintf(" Занято мест %d, обеспечено ставок на %d.", len(inv.Shifts), inv.ShiftObligations)
		}
	}
	if withBooking {
		for _, point := range inv.Bakeries {
			if c, ok := inv.Collections[point.ID]; ok {
				end, _ := utc(c.Due)
				if !c.Auto && inv.Shifts[c.ID].Worker == "" && end.Sub(m.now) < 40*stepPeriod {
					out.Summary += fmt.Sprintf(" Для сбора %s без касаний можно не успеть к сроку.", c.ID)
				}
			}
		}
	}
	if withClose {
		for _, b := range inv.Bakeries {
			if inv.Profiles[b.Owner].Wallet+b.Cash < buyoutLimit {
				out.Summary += fmt.Sprintf(" После закрытия %s для новой точки не хватит %d.", b.ID, buyoutLimit-b.Cash-inv.Profiles[b.Owner].Wallet)
			}
		}
	}
	if withMeals {
		out.Hints = map[string]string{}
		for id := range inv.Profiles {
			if hint := inv.hint(id); hint != "" {
				out.Hints[id] = hint
			}
		}
	}
	if withExchange {
		out.Board = map[string][]offer{}
		for id := range inv.Profiles {
			if withSolo {
				out.Board[id] = inv.replacementBoard(id)
			} else {
				out.Board[id] = inv.board(id)
			}
		}
	}
	return out, nil
}

// RunScenario runs exactly one versioned document in a fresh world.
// Malformed documents fail before execution. Action errors are reported
// separately from decisions on registered events.
func RunScenario(in io.Reader, out io.Writer) error {
	raw, err := io.ReadAll(in)
	if err != nil {
		return err
	}
	if !utf8.Valid(raw) || !json.Valid(raw) {
		return errors.New("ожидается один JSON-сценарий UTF-8")
	}
	if err := validateValue(json.NewDecoder(bytes.NewReader(raw))); err != nil {
		return err
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	var input scenario
	if err := d.Decode(&input); err != nil {
		return err
	}
	result, err := simulate(input)
	if err != nil {
		return err
	}
	return json.NewEncoder(out).Encode(result)
}
