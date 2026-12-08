// Package stock is the batch-and-expiry inventory: every receipt is a batch
// with its own manufacturing and expiry date, stock leaves in first-expired-
// first-out order, and the register can say each morning what to use first,
// what to mark down and what has to come off the shelf.
//
// It is pure logic over plain structs: no files, no clock, no network. The
// caller passes "today" in, so every rule is testable on a fixed date.
package stock

import (
	"fmt"
	"sort"
	"strings"
)

// Policy is the order stock leaves the shelf in.
type Policy string

const (
	// FEFO — first expired, first out — is the rule for anything with a date
	// on it: the batch that dies first is used first, whatever order it came in.
	FEFO Policy = "fefo"
	// FIFO — first in, first out — is for undated goods (sugar in sacks,
	// disposables) where the oldest receipt goes first.
	FIFO Policy = "fifo"
)

// DateMark is which date is printed on the pack. The difference matters: a
// use-by/expiry date is a safety limit and stock past it must not be sold; a
// best-before date is a quality limit.
type DateMark string

const (
	UseBy      DateMark = "use-by"
	BestBefore DateMark = "best-before"
)

// Item is a stock-keeping unit: one product, in one base unit of count.
type Item struct {
	SKU  string `json:"sku"`
	Name string `json:"name"`
	// Unit is the base unit every quantity is counted in — pcs, g, ml, pack.
	// Quantities are whole numbers of it, so count grams, not kilograms.
	Unit   string `json:"unit"`
	Policy Policy `json:"policy"`
	// Mark is the date this product usually carries; a batch can differ.
	Mark DateMark `json:"mark"`
	// NearDays is how many days before expiry this item counts as near
	// expiry. Zero means "use the register's default".
	NearDays int `json:"nearDays"`
	// ShelfLifeDays lets a receipt with only a manufacturing date get an
	// expiry worked out. Zero means "not set": type the date from the pack.
	ShelfLifeDays int `json:"shelfLifeDays"`
}

// Batch is one receipt of one item, with the dates printed on it.
type Batch struct {
	ID        string   `json:"id"`
	SKU       string   `json:"sku"`
	Lot       string   `json:"lot"`
	Supplier  string   `json:"supplier"`
	Location  string   `json:"location"`
	Mfg       Date     `json:"mfg"`
	Expiry    Date     `json:"expiry"`
	Mark      DateMark `json:"mark"`
	Received  Date     `json:"received"`
	QtyIn     int64    `json:"qtyIn"`
	OnHand    int64    `json:"onHand"`
	CostMinor int64    `json:"costMinor"` // landed cost of the whole QtyIn
	Hold      bool     `json:"hold"`
	HoldWhy   string   `json:"holdWhy"`
}

// ValueOf is the cost value of qty units of this batch. Values are always
// worked from the batch total so that the values of every movement out of a
// batch add up to exactly what it cost.
func (b Batch) ValueOf(qty int64) int64 { return Prorate(b.CostMinor, qty, b.QtyIn) }

// Movement kinds in the stock ledger.
const (
	MoveReceive  = "receive"
	MoveIssue    = "issue"
	MoveWriteOff = "write-off"
)

// Movement is one line of the stock ledger. It is append-only.
type Movement struct {
	Seq        int    `json:"seq"`
	Date       Date   `json:"date"`
	Kind       string `json:"kind"`
	SKU        string `json:"sku"`
	BatchID    string `json:"batchId"`
	Qty        int64  `json:"qty"`
	ValueMinor int64  `json:"valueMinor"`
	Reason     string `json:"reason,omitempty"`
	OutOfOrder bool   `json:"outOfOrder,omitempty"`
}

// Markdown is one rung of the markdown ladder: within this many days of the
// date, take this much off.
type Markdown struct {
	WithinDays int `json:"withinDays"`
	PercentOff int `json:"percentOff"`
}

// Settings are the owner's own thresholds. None of them is a legal figure.
type Settings struct {
	Business string `json:"business"`
	Currency string `json:"currency"` // INR or PHP; display only
	// NearDays is the default near-expiry window.
	NearDays int `json:"nearDays"`
	// Ladder is the markdown ladder, a convention of this tool.
	Ladder []Markdown `json:"ladder"`
	// UsageWindowDays is how far back average daily usage is measured.
	UsageWindowDays int `json:"usageWindowDays"`
	// DeadStockDays: stock of an item that has not moved in this many days
	// is dead stock.
	DeadStockDays int `json:"deadStockDays"`
	// DispatchMinPercent is the least remaining shelf life, as a percentage
	// of the whole, that a batch must have to be picked for dispatch to a
	// buyer. Zero turns the check off. A platform or buyer may require one;
	// the figure is theirs to set and the tool ships none.
	DispatchMinPercent int `json:"dispatchMinPercent"`
	// AllowPastBestBefore lets best-before stock still be picked after its
	// date. Off by default: the tool will not choose that for the owner.
	AllowPastBestBefore bool `json:"allowPastBestBefore"`
}

// Defaults are this tool's conventions, each one editable.
const (
	DefaultNearDays    = 7
	DefaultUsageWindow = 28
	DefaultDeadStock   = 60
)

// DefaultLadder: half off on the last day or the day before, a quarter off
// within three days. A convention, not a rule.
func DefaultLadder() []Markdown {
	return []Markdown{{WithinDays: 1, PercentOff: 50}, {WithinDays: 3, PercentOff: 25}}
}

// Register is the whole of one business's stock.
type Register struct {
	Settings  Settings   `json:"settings"`
	Items     []Item     `json:"items"`
	Batches   []Batch    `json:"batches"`
	Movements []Movement `json:"movements"`
	NextBatch int        `json:"nextBatch"`
}

// New is an empty register with the default settings.
func New() *Register {
	r := &Register{}
	r.Normalise()
	return r
}

// Normalise fills defaults and puts slices in a stable order. It is run after
// loading a file, so a hand-edited or older data file still works.
func (r *Register) Normalise() {
	s := &r.Settings
	if s.Currency != "PHP" {
		s.Currency = "INR"
	}
	if s.NearDays <= 0 {
		s.NearDays = DefaultNearDays
	}
	if s.UsageWindowDays <= 0 {
		s.UsageWindowDays = DefaultUsageWindow
	}
	if s.DeadStockDays <= 0 {
		s.DeadStockDays = DefaultDeadStock
	}
	if s.Ladder == nil {
		s.Ladder = DefaultLadder()
	}
	sort.SliceStable(s.Ladder, func(i, j int) bool { return s.Ladder[i].WithinDays < s.Ladder[j].WithinDays })
	if r.Items == nil {
		r.Items = []Item{}
	}
	if r.Batches == nil {
		r.Batches = []Batch{}
	}
	if r.Movements == nil {
		r.Movements = []Movement{}
	}
	for i := range r.Items {
		if r.Items[i].Policy != FIFO {
			r.Items[i].Policy = FEFO
		}
		if r.Items[i].Mark != BestBefore {
			r.Items[i].Mark = UseBy
		}
	}
	for i := range r.Batches {
		if r.Batches[i].Mark != BestBefore {
			r.Batches[i].Mark = UseBy
		}
	}
	sort.SliceStable(r.Items, func(i, j int) bool { return r.Items[i].SKU < r.Items[j].SKU })
	if r.NextBatch < len(r.Batches)+1 {
		r.NextBatch = len(r.Batches) + 1
	}
}

// ValidateSettings refuses settings that would make the arithmetic
// meaningless, so a slip at the form is caught at the form.
func ValidateSettings(s Settings) error {
	if s.Currency != "" && s.Currency != "INR" && s.Currency != "PHP" {
		return fmt.Errorf("currency must be INR or PHP")
	}
	if s.NearDays < 0 || s.NearDays > 3650 {
		return fmt.Errorf("the near-expiry window must be between 0 and 3650 days")
	}
	if s.UsageWindowDays < 0 || s.UsageWindowDays > 365 {
		return fmt.Errorf("the usage window must be between 1 and 365 days")
	}
	if s.DeadStockDays < 0 || s.DeadStockDays > 3650 {
		return fmt.Errorf("the dead-stock window must be between 1 and 3650 days")
	}
	if s.DispatchMinPercent < 0 || s.DispatchMinPercent > 100 {
		return fmt.Errorf("the dispatch minimum must be a percentage from 0 to 100")
	}
	for _, step := range s.Ladder {
		if step.WithinDays < 0 || step.WithinDays > 3650 {
			return fmt.Errorf("a markdown step's days must be between 0 and 3650")
		}
		if step.PercentOff < 1 || step.PercentOff > 100 {
			return fmt.Errorf("a markdown step must take off between 1 and 100 per cent")
		}
	}
	return nil
}

// Item finds an item by SKU.
func (r *Register) Item(sku string) (Item, bool) {
	for _, it := range r.Items {
		if it.SKU == sku {
			return it, true
		}
	}
	return Item{}, false
}

func (r *Register) batchIndex(id string) int {
	for i := range r.Batches {
		if r.Batches[i].ID == id {
			return i
		}
	}
	return -1
}

// Batch finds a batch by ID.
func (r *Register) Batch(id string) (Batch, bool) {
	if i := r.batchIndex(id); i >= 0 {
		return r.Batches[i], true
	}
	return Batch{}, false
}

// NearDaysFor is the near-expiry window for an item.
func (r *Register) NearDaysFor(it Item) int {
	if it.NearDays > 0 {
		return it.NearDays
	}
	return r.Settings.NearDays
}

func cleanText(s string, max int) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > max {
		s = string(r[:max])
	}
	return s
}

func (r *Register) record(m Movement) Movement {
	m.Seq = len(r.Movements) + 1
	if n := len(r.Movements); n > 0 && r.Movements[n-1].Seq >= m.Seq {
		m.Seq = r.Movements[n-1].Seq + 1
	}
	r.Movements = append(r.Movements, m)
	return m
}
