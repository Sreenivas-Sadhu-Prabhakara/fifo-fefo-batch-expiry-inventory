package stock

import (
	"fmt"
	"sort"
	"strings"
)

// Purpose is what the stock is being picked for. It matters only for the
// dispatch minimum: stock going to a buyer may need more shelf life left than
// stock going into today's cooking.
type Purpose string

const (
	ForUse      Purpose = "use"
	ForDispatch Purpose = "dispatch"
)

// sortsBefore is the picking order. FEFO: earliest date first, undated last;
// equal dates go oldest receipt first, then by batch ID so the order is total
// and the same every time. FIFO: oldest receipt first.
func sortsBefore(a, b Batch, policy Policy) bool {
	if policy == FEFO && a.Expiry != b.Expiry {
		switch {
		case a.Expiry.Zero():
			return false
		case b.Expiry.Zero():
			return true
		default:
			return a.Expiry.Before(b.Expiry)
		}
	}
	if a.Received != b.Received {
		return a.Received.Before(b.Received)
	}
	return a.ID < b.ID
}

// strictlyEarlier is whether a must go before b by the policy's own key —
// the expiry for FEFO, the receipt for FIFO. Two batches with the same date are
// interchangeable, and choosing one over the other is not an override.
func strictlyEarlier(a, b Batch, policy Policy) bool {
	if policy == FEFO {
		return !a.Expiry.Zero() && (b.Expiry.Zero() || a.Expiry.Before(b.Expiry))
	}
	return a.Received.Before(b.Received)
}

// Expired reports whether a batch is past its date on a day. The date on the
// pack is the last good day: stock is fine through it and past it the day
// after.
func (b Batch) Expired(on Date) bool { return !b.Expiry.Zero() && on.After(b.Expiry) }

// DaysLeft is the days from on to the date on the pack: 0 on the date itself,
// negative once past it.
func (b Batch) DaysLeft(on Date) int { return DaysBetween(on, b.Expiry) }

// RemainingPercent is the share of the batch's whole shelf life still left on
// a day, rounded down, or -1 if either date is missing.
func (b Batch) RemainingPercent(on Date) int {
	if b.Mfg.Zero() || b.Expiry.Zero() {
		return -1
	}
	total := DaysBetween(b.Mfg, b.Expiry)
	if total <= 0 {
		return 0
	}
	left := DaysBetween(on, b.Expiry)
	if left <= 0 {
		return 0
	}
	if left >= total {
		return 100
	}
	return left * 100 / total
}

// blockReason says why a batch with stock may not be picked on a day, or ""
// if it may.
func (r *Register) blockReason(b Batch, on Date, purpose Purpose) string {
	switch {
	case on.Before(b.Received):
		return "not yet received on " + on.String() + " (received " + b.Received.String() + ")"
	case b.Hold:
		return "on hold — " + b.HoldWhy
	case b.Expired(on) && b.Mark == UseBy:
		return "past its use-by/expiry date (" + b.Expiry.String() + "): it must not be used or sold"
	case b.Expired(on) && !r.Settings.AllowPastBestBefore:
		return "past its best-before date (" + b.Expiry.String() + ")"
	}
	if purpose == ForDispatch && r.Settings.DispatchMinPercent > 0 {
		if pct := b.RemainingPercent(on); pct >= 0 && pct < r.Settings.DispatchMinPercent {
			return fmt.Sprintf("%d%% of shelf life left, under the %d%% dispatch minimum", pct, r.Settings.DispatchMinPercent)
		}
	}
	return ""
}

// Queue is every batch of an item with stock, in picking order.
func (r *Register) Queue(sku string) []Batch {
	it, _ := r.Item(sku)
	var out []Batch
	for _, b := range r.Batches {
		if b.SKU == sku && b.OnHand > 0 {
			out = append(out, b)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return sortsBefore(out[i], out[j], it.Policy) })
	return out
}

// PickLine is one batch to take from.
type PickLine struct {
	BatchID  string   `json:"batchId"`
	Lot      string   `json:"lot"`
	Location string   `json:"location"`
	Expiry   Date     `json:"expiry"`
	Mark     DateMark `json:"mark"`
	DaysLeft *int     `json:"daysLeft"`
	Qty      int64    `json:"qty"`
}

// Skipped is a batch with stock that the plan stepped over, and why.
type Skipped struct {
	BatchID string `json:"batchId"`
	Lot     string `json:"lot"`
	OnHand  int64  `json:"onHand"`
	Reason  string `json:"reason"`
}

// PickPlan is the answer to "where do I take this from?".
type PickPlan struct {
	SKU     string     `json:"sku"`
	Name    string     `json:"name"`
	Unit    string     `json:"unit"`
	Policy  Policy     `json:"policy"`
	Qty     int64      `json:"qty"`
	Lines   []PickLine `json:"lines"`
	Short   int64      `json:"short"`
	Skipped []Skipped  `json:"skipped"`
}

// PlanPick works out which batches to take qty from, in FEFO (or FIFO)
// order, stepping over anything held, past its date, or too short-dated for
// dispatch. It changes nothing.
func (r *Register) PlanPick(sku string, qty int64, on Date, purpose Purpose) (PickPlan, error) {
	sku = strings.TrimSpace(sku)
	it, ok := r.Item(sku)
	if !ok {
		return PickPlan{}, fmt.Errorf("no item %q", sku)
	}
	if qty <= 0 {
		return PickPlan{}, fmt.Errorf("the quantity must be at least 1")
	}
	if purpose == "" {
		purpose = ForUse
	}
	if purpose != ForUse && purpose != ForDispatch {
		return PickPlan{}, fmt.Errorf("purpose must be use or dispatch")
	}
	plan := PickPlan{SKU: sku, Name: it.Name, Unit: it.Unit, Policy: it.Policy, Qty: qty, Lines: []PickLine{}, Skipped: []Skipped{}}
	need := qty
	for _, b := range r.Queue(sku) {
		if why := r.blockReason(b, on, purpose); why != "" {
			plan.Skipped = append(plan.Skipped, Skipped{BatchID: b.ID, Lot: b.Lot, OnHand: b.OnHand, Reason: why})
			continue
		}
		if need == 0 {
			continue
		}
		take := min(need, b.OnHand)
		need -= take
		line := PickLine{BatchID: b.ID, Lot: b.Lot, Location: b.Location, Expiry: b.Expiry, Mark: b.Mark, Qty: take}
		if !b.Expiry.Zero() {
			d := b.DaysLeft(on)
			line.DaysLeft = &d
		}
		plan.Lines = append(plan.Lines, line)
	}
	plan.Short = need
	return plan, nil
}
