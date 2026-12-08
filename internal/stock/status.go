package stock

import "sort"

// Status is the traffic light on one batch.
type Status string

const (
	StatusExpired  Status = "expired"   // past use-by/expiry: off the shelf
	StatusPastBB   Status = "past-best" // past best-before
	StatusHold     Status = "hold"      // quarantined
	StatusMarkdown Status = "markdown"  // inside the markdown ladder
	StatusNear     Status = "near"      // inside the near-expiry window
	StatusOK       Status = "ok"
	StatusUndated  Status = "undated"
)

var statusRank = map[Status]int{StatusExpired: 0, StatusPastBB: 1, StatusHold: 2, StatusMarkdown: 3, StatusNear: 4, StatusOK: 5, StatusUndated: 6}

// BatchView is a batch as the shelf sees it on one day.
type BatchView struct {
	Batch
	Name   string `json:"name"`
	Unit   string `json:"unit"`
	Status Status `json:"status"`
	// DaysLeft is nil for an undated batch.
	DaysLeft     *int  `json:"daysLeft"`
	RemainingPct int   `json:"remainingPct"`
	ValueMinor   int64 `json:"valueMinor"`
	// Rank is the batch's place in its item's picking queue; 1 is used first.
	Rank int `json:"rank"`
	// AtRisk is how much of the batch will still be here on its date at the
	// item's recent rate of use. -1 means there is no usage to project from.
	AtRisk      int64 `json:"atRisk"`
	AtRiskMinor int64 `json:"atRiskMinor"`
}

// LadderPercent is the markdown for a batch with daysLeft to go: the rung
// with the smallest window that still covers it, or 0 if none does.
func (s Settings) LadderPercent(daysLeft int) int {
	if daysLeft < 0 {
		return 0
	}
	for _, step := range s.Ladder { // sorted by WithinDays ascending
		if daysLeft <= step.WithinDays {
			return step.PercentOff
		}
	}
	return 0
}

// mildestPercent is the smallest markdown on the ladder, used when the stock
// is not yet inside the ladder but will not sell in time at the current rate.
func (s Settings) mildestPercent() int {
	pct := 0
	for _, step := range s.Ladder {
		if pct == 0 || step.PercentOff < pct {
			pct = step.PercentOff
		}
	}
	return pct
}

// Usage is the quantity of an item issued over the usage window ending on
// (and including) on. Write-offs are waste, not demand, and are left out.
func (r *Register) Usage(sku string, on Date) (qty int64, windowDays int) {
	window := r.Settings.UsageWindowDays
	for _, m := range r.Movements {
		if m.SKU != sku || m.Kind != MoveIssue {
			continue
		}
		if age := DaysBetween(m.Date, on); age >= 0 && age < window {
			qty += m.Qty
		}
	}
	return qty, window
}

// maxHorizon bounds the projection; ten years of daily steps is nothing.
const maxHorizon = 3660

// Projection says, for each dated batch of an item, how much will still be
// on the shelf when its date passes if use carries on at the recent average
// rate and stock is drawn in picking order. It returns nil when there is no
// usage in the window to project from.
//
// Demand is spread evenly: by the end of day d (today is day 0) the item will
// have used floor(usage × (d+1) ÷ window) units. Each day's demand is drawn
// from the first batch in the queue that is still usable that day; a batch
// whose date passes with stock left keeps that stock as at risk. Integer
// arithmetic throughout, so the answer is exact and repeatable.
func (r *Register) Projection(sku string, on Date) map[string]int64 {
	used, window := r.Usage(sku, on)
	if used == 0 {
		return nil
	}
	var queue []Batch
	horizon := -1
	for _, b := range r.Queue(sku) {
		if r.blockReason(b, on, ForUse) != "" {
			continue
		}
		queue = append(queue, b)
		if !b.Expiry.Zero() && (b.Mark == UseBy || !r.Settings.AllowPastBestBefore) {
			horizon = max(horizon, b.DaysLeft(on))
		}
	}
	horizon = min(horizon, maxHorizon)
	left := make([]int64, len(queue))
	for i, b := range queue {
		left[i] = b.OnHand
	}
	usable := func(b Batch, day int) bool {
		if b.Expiry.Zero() || (b.Mark == BestBefore && r.Settings.AllowPastBestBefore) {
			return true
		}
		return day <= b.DaysLeft(on)
	}
	var drawn int64 // demand met so far, cumulative
	for day := 0; day <= horizon; day++ {
		demand := used*int64(day+1)/int64(window) - drawn
		drawn += demand
		for i := 0; i < len(queue) && demand > 0; i++ {
			if left[i] == 0 || !usable(queue[i], day) {
				continue
			}
			take := min(demand, left[i])
			left[i] -= take
			demand -= take
		}
	}
	out := map[string]int64{}
	for i, b := range queue {
		if usable(b, horizon+1) {
			continue // undated, best-before allowed past its date, or beyond the horizon
		}
		out[b.ID] = left[i]
	}
	return out
}

// Views is every batch with stock on hand, as it stands on a day, worst first.
func (r *Register) Views(on Date) []BatchView {
	out := []BatchView{}
	for _, it := range r.Items {
		proj := r.Projection(it.SKU, on)
		near := r.NearDaysFor(it)
		rank := 0
		for _, b := range r.Queue(it.SKU) {
			v := BatchView{Batch: b, Name: it.Name, Unit: it.Unit, RemainingPct: b.RemainingPercent(on), ValueMinor: b.ValueOf(b.OnHand), AtRisk: -1}
			if r.blockReason(b, on, ForUse) == "" {
				rank++
				v.Rank = rank
			}
			if proj != nil {
				if risk, ok := proj[b.ID]; ok {
					v.AtRisk, v.AtRiskMinor = risk, b.ValueOf(risk)
				} else {
					v.AtRisk = 0
				}
			}
			if !b.Expiry.Zero() {
				d := b.DaysLeft(on)
				v.DaysLeft = &d
			}
			v.Status = r.status(b, on, near)
			out = append(out, v)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if statusRank[a.Status] != statusRank[b.Status] {
			return statusRank[a.Status] < statusRank[b.Status]
		}
		if (a.DaysLeft == nil) != (b.DaysLeft == nil) {
			return a.DaysLeft != nil
		}
		if a.DaysLeft != nil && *a.DaysLeft != *b.DaysLeft {
			return *a.DaysLeft < *b.DaysLeft
		}
		return a.ID < b.ID
	})
	return out
}

func (r *Register) status(b Batch, on Date, near int) Status {
	switch {
	case b.Expired(on) && b.Mark == UseBy:
		return StatusExpired
	case b.Expired(on):
		return StatusPastBB
	case b.Hold:
		return StatusHold
	case b.Expiry.Zero():
		return StatusUndated
	case r.Settings.LadderPercent(b.DaysLeft(on)) > 0:
		return StatusMarkdown
	case b.DaysLeft(on) <= near:
		return StatusNear
	}
	return StatusOK
}
