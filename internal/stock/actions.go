package stock

import (
	"fmt"
	"sort"
)

// Action kinds on the daily list, in the order they matter.
const (
	ActPull      = "pull"        // past its date: off the shelf now
	ActMarkDown  = "mark-down"   // will not sell in time: mark it down now
	ActUseFirst  = "use-first"   // first in the queue and close to its date
	ActHold      = "review-hold" // on hold: release it or write it off
	ActDeadStock = "dead-stock"  // has not moved: return, bundle or move it
)

var actionPriority = map[string]int{ActPull: 1, ActMarkDown: 2, ActUseFirst: 3, ActHold: 4, ActDeadStock: 5}

// Action is one line of the morning list.
type Action struct {
	Priority   int    `json:"priority"`
	Kind       string `json:"kind"`
	SKU        string `json:"sku"`
	Name       string `json:"name"`
	Unit       string `json:"unit"`
	BatchID    string `json:"batchId"`
	Lot        string `json:"lot"`
	Location   string `json:"location"`
	Expiry     Date   `json:"expiry"`
	DaysLeft   *int   `json:"daysLeft"`
	Qty        int64  `json:"qty"`
	ValueMinor int64  `json:"valueMinor"`
	PercentOff int    `json:"percentOff"`
	Why        string `json:"why"`
}

// lastIssue is the last day an item was issued, or the zero date.
func (r *Register) lastIssue(sku string) Date {
	var last Date
	for _, m := range r.Movements {
		if m.SKU == sku && m.Kind == MoveIssue && (last.Zero() || m.Date.After(last)) {
			last = m.Date
		}
	}
	return last
}

// stale is whether a batch is dead stock on a day: received at least the
// dead-stock window ago, and its item not issued at all within that window.
func (r *Register) stale(b Batch, on Date) bool {
	window := r.Settings.DeadStockDays
	if DaysBetween(b.Received, on) < window {
		return false
	}
	last := r.lastIssue(b.SKU)
	return last.Zero() || DaysBetween(last, on) >= window
}

// Actions is the "use first / mark down now" list for a day.
func (r *Register) Actions(on Date) []Action {
	out := []Action{}
	views := r.Views(on)
	for _, v := range views {
		it, _ := r.Item(v.SKU)
		a := Action{SKU: v.SKU, Name: v.Name, Unit: v.Unit, BatchID: v.ID, Lot: v.Lot, Location: v.Location, Expiry: v.Expiry, DaysLeft: v.DaysLeft, Qty: v.OnHand, ValueMinor: v.ValueMinor}
		switch {
		case v.Status == StatusExpired:
			a.Kind = ActPull
			a.Why = fmt.Sprintf("Past its use-by/expiry date of %s. Take it off the shelf and out of the kitchen, and write it off.", v.Expiry)
		case v.Status == StatusPastBB:
			a.Kind = ActPull
			a.Why = fmt.Sprintf("Past its best-before date of %s. Take it off sale; decide on quality before any other use.", v.Expiry)
		case v.Status == StatusHold:
			a.Kind = ActHold
			a.Why = "On hold — " + v.HoldWhy + ". Release it or write it off; held stock is never picked."
		case v.AtRisk > 0:
			a.Kind = ActMarkDown
			a.Qty, a.ValueMinor = v.AtRisk, v.AtRiskMinor
			a.PercentOff = r.Settings.LadderPercent(*v.DaysLeft)
			if a.PercentOff == 0 {
				a.PercentOff = r.Settings.mildestPercent()
			}
			used, window := r.Usage(v.SKU, on)
			a.Why = fmt.Sprintf("At the last %d days' use (%d %s) about %d %s of this batch will still be here on %s.", window, used, v.Unit, v.AtRisk, v.Unit, v.Expiry)
		case v.AtRisk < 0 && v.DaysLeft != nil && r.Settings.LadderPercent(*v.DaysLeft) > 0:
			a.Kind = ActMarkDown
			a.PercentOff = r.Settings.LadderPercent(*v.DaysLeft)
			a.Why = fmt.Sprintf("%s left before %s and no use recorded in the last %d days to clear it.", daysPhrase(*v.DaysLeft), v.Expiry, r.Settings.UsageWindowDays)
		case r.stale(v.Batch, on):
			a.Kind = ActDeadStock
			a.Why = fmt.Sprintf("Received %s and %s has not been issued in the last %d days. Return it, bundle it or move it before it dates.", v.Received, v.SKU, r.Settings.DeadStockDays)
		case v.Rank == 1 && v.DaysLeft != nil && *v.DaysLeft <= r.NearDaysFor(it):
			a.Kind = ActUseFirst
			a.Why = fmt.Sprintf("First in %s order and %s left. Use this batch before opening any other.", policyName(it.Policy), daysPhrase(*v.DaysLeft))
		default:
			continue
		}
		a.Priority = actionPriority[a.Kind]
		out = append(out, a)
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Priority != b.Priority {
			return a.Priority < b.Priority
		}
		if (a.DaysLeft == nil) != (b.DaysLeft == nil) {
			return a.DaysLeft != nil
		}
		if a.DaysLeft != nil && *a.DaysLeft != *b.DaysLeft {
			return *a.DaysLeft < *b.DaysLeft
		}
		return a.ValueMinor > b.ValueMinor
	})
	return out
}

func daysPhrase(n int) string {
	switch {
	case n == 0:
		return "its last good day today"
	case n == 1:
		return "1 day"
	}
	return fmt.Sprintf("%d days", n)
}

func policyName(p Policy) string {
	if p == FIFO {
		return "FIFO"
	}
	return "FEFO"
}

// DeadStock is the money tied up in stock that is lost or will not move.
type DeadStock struct {
	OnHandMinor int64 `json:"onHandMinor"`
	// ExpiredMinor is stock past its date: already lost.
	ExpiredMinor int64 `json:"expiredMinor"`
	// NoMoveMinor is in-date stock of items that have not been issued in the
	// dead-stock window.
	NoMoveMinor int64 `json:"noMoveMinor"`
	// DeadMinor is ExpiredMinor + NoMoveMinor: the dead-stock value.
	DeadMinor int64 `json:"deadMinor"`
	// AtRiskMinor is in-date stock that will still be here on its date at
	// the current rate of use — tomorrow's dead stock unless it is marked down.
	AtRiskMinor int64 `json:"atRiskMinor"`
	HoldMinor   int64 `json:"holdMinor"`
	// WrittenOffMinor is the value written off in the usage window.
	WrittenOffMinor int64     `json:"writtenOffMinor"`
	Rows            []DeadRow `json:"rows"`
}

// DeadRow is the same split for one item.
type DeadRow struct {
	SKU          string `json:"sku"`
	Name         string `json:"name"`
	OnHandMinor  int64  `json:"onHandMinor"`
	ExpiredMinor int64  `json:"expiredMinor"`
	NoMoveMinor  int64  `json:"noMoveMinor"`
	AtRiskMinor  int64  `json:"atRiskMinor"`
}

// DeadStockOn totals dead and at-risk stock value on a day.
func (r *Register) DeadStockOn(on Date) DeadStock {
	out := DeadStock{Rows: []DeadRow{}}
	rows := map[string]*DeadRow{}
	var order []string
	for _, v := range r.Views(on) {
		row, ok := rows[v.SKU]
		if !ok {
			row = &DeadRow{SKU: v.SKU, Name: v.Name}
			rows[v.SKU] = row
			order = append(order, v.SKU)
		}
		row.OnHandMinor += v.ValueMinor
		switch {
		case v.Status == StatusExpired || v.Status == StatusPastBB:
			row.ExpiredMinor += v.ValueMinor
		case r.stale(v.Batch, on):
			row.NoMoveMinor += v.ValueMinor
		case v.AtRisk > 0:
			row.AtRiskMinor += v.AtRiskMinor
		}
		if v.Hold {
			out.HoldMinor += v.ValueMinor
		}
	}
	for _, sku := range order {
		row := rows[sku]
		out.OnHandMinor += row.OnHandMinor
		out.ExpiredMinor += row.ExpiredMinor
		out.NoMoveMinor += row.NoMoveMinor
		out.AtRiskMinor += row.AtRiskMinor
		if row.ExpiredMinor+row.NoMoveMinor+row.AtRiskMinor > 0 {
			out.Rows = append(out.Rows, *row)
		}
	}
	out.DeadMinor = out.ExpiredMinor + out.NoMoveMinor
	for _, m := range r.Movements {
		if age := DaysBetween(m.Date, on); m.Kind == MoveWriteOff && age >= 0 && age < r.Settings.UsageWindowDays {
			out.WrittenOffMinor += m.ValueMinor
		}
	}
	sort.SliceStable(out.Rows, func(i, j int) bool {
		a, b := out.Rows[i], out.Rows[j]
		return a.ExpiredMinor+a.NoMoveMinor+a.AtRiskMinor > b.ExpiredMinor+b.NoMoveMinor+b.AtRiskMinor
	})
	return out
}
