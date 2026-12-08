package stock

import (
	"fmt"
	"regexp"
	"strings"
)

var skuPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,39}$`)

// PutItem adds an item or replaces the one with the same SKU.
func (r *Register) PutItem(in Item) (Item, error) {
	in.SKU = strings.TrimSpace(in.SKU)
	in.Name = cleanText(in.Name, 120)
	in.Unit = cleanText(in.Unit, 16)
	if !skuPattern.MatchString(in.SKU) {
		return Item{}, fmt.Errorf("a SKU is 1–40 letters, digits, dots, hyphens or underscores, starting with a letter or digit")
	}
	if in.Name == "" {
		return Item{}, fmt.Errorf("the item needs a name")
	}
	if in.Unit == "" {
		in.Unit = "pcs"
	}
	switch in.Policy {
	case "", FEFO:
		in.Policy = FEFO
	case FIFO:
	default:
		return Item{}, fmt.Errorf("policy must be fefo or fifo")
	}
	switch in.Mark {
	case "", UseBy:
		in.Mark = UseBy
	case BestBefore:
	default:
		return Item{}, fmt.Errorf("date mark must be use-by or best-before")
	}
	if in.NearDays < 0 || in.NearDays > 3650 {
		return Item{}, fmt.Errorf("near-expiry days must be between 0 and 3650")
	}
	if in.ShelfLifeDays < 0 || in.ShelfLifeDays > 3650*3 {
		return Item{}, fmt.Errorf("shelf life must be between 0 and 10950 days")
	}
	for i := range r.Items {
		if r.Items[i].SKU == in.SKU {
			r.Items[i] = in
			return in, nil
		}
	}
	r.Items = append(r.Items, in)
	r.Normalise()
	return in, nil
}

// RemoveItem deletes an item that has no stock left. Its history stays in
// the ledger.
func (r *Register) RemoveItem(sku string) error {
	if _, ok := r.Item(sku); !ok {
		return fmt.Errorf("no item %q", sku)
	}
	for _, b := range r.Batches {
		if b.SKU == sku && b.OnHand > 0 {
			return fmt.Errorf("%s still has %d on hand in batch %s: issue or write it off first", sku, b.OnHand, b.ID)
		}
	}
	kept := r.Items[:0]
	for _, it := range r.Items {
		if it.SKU != sku {
			kept = append(kept, it)
		}
	}
	r.Items = kept
	return nil
}

// Receive books a new batch in. The expiry comes from the pack; if only a
// manufacturing date was typed and the item has a shelf life set, the expiry
// is worked out as mfg + shelf life. A dated (FEFO) item will not be received
// without a date, because a batch with no date cannot be put in FEFO order.
func (r *Register) Receive(in Batch, on Date) (Batch, error) {
	it, ok := r.Item(strings.TrimSpace(in.SKU))
	if !ok {
		return Batch{}, fmt.Errorf("no item %q: add the item first", in.SKU)
	}
	b := Batch{
		SKU:       it.SKU,
		Lot:       cleanText(in.Lot, 60),
		Supplier:  cleanText(in.Supplier, 80),
		Location:  cleanText(in.Location, 60),
		Mfg:       in.Mfg,
		Expiry:    in.Expiry,
		Mark:      in.Mark,
		Received:  in.Received,
		QtyIn:     in.QtyIn,
		CostMinor: in.CostMinor,
	}
	if b.Received.Zero() {
		b.Received = on
	}
	if b.Mark == "" {
		b.Mark = it.Mark
	}
	if b.Mark != UseBy && b.Mark != BestBefore {
		return Batch{}, fmt.Errorf("date mark must be use-by or best-before")
	}
	if b.QtyIn <= 0 {
		return Batch{}, fmt.Errorf("the quantity received must be at least 1 %s", it.Unit)
	}
	if b.CostMinor < 0 {
		return Batch{}, fmt.Errorf("the cost cannot be negative")
	}
	if b.Expiry.Zero() && !b.Mfg.Zero() && it.ShelfLifeDays > 0 {
		b.Expiry = AddDays(b.Mfg, it.ShelfLifeDays)
	}
	if b.Expiry.Zero() && it.Policy == FEFO {
		return Batch{}, fmt.Errorf("%s is a dated (FEFO) item: type the date from the pack, or a manufacturing date and a shelf life on the item", it.SKU)
	}
	if !b.Mfg.Zero() && !b.Expiry.Zero() && b.Expiry.Before(b.Mfg) {
		return Batch{}, fmt.Errorf("the expiry %s is before the manufacturing date %s", b.Expiry, b.Mfg)
	}
	if !b.Mfg.Zero() && b.Mfg.After(b.Received) {
		return Batch{}, fmt.Errorf("the manufacturing date %s is after the day it was received, %s", b.Mfg, b.Received)
	}
	if !b.Expiry.Zero() && b.Expiry.Before(b.Received) {
		return Batch{}, fmt.Errorf("this batch was already past its date (%s) on the day it was received: refuse it at the door rather than book it in", b.Expiry)
	}
	b.OnHand = b.QtyIn
	b.ID = r.nextBatchID()
	r.Batches = append(r.Batches, b)
	r.record(Movement{Date: b.Received, Kind: MoveReceive, SKU: b.SKU, BatchID: b.ID, Qty: b.QtyIn, ValueMinor: b.CostMinor})
	return b, nil
}

func (r *Register) nextBatchID() string {
	for {
		id := fmt.Sprintf("B%04d", r.NextBatch)
		r.NextBatch++
		if r.batchIndex(id) < 0 {
			return id
		}
	}
}

// RemoveBatch deletes a batch booked in by mistake. Only a batch nothing has
// been issued or written off from can go; anything else is history.
func (r *Register) RemoveBatch(id string) error {
	i := r.batchIndex(id)
	if i < 0 {
		return fmt.Errorf("no batch %s", id)
	}
	for _, m := range r.Movements {
		if m.BatchID == id && m.Kind != MoveReceive {
			return fmt.Errorf("batch %s has stock movements: write the rest off instead of deleting it", id)
		}
	}
	r.Batches = append(r.Batches[:i], r.Batches[i+1:]...)
	kept := r.Movements[:0]
	for _, m := range r.Movements {
		if m.BatchID != id {
			kept = append(kept, m)
		}
	}
	r.Movements = kept
	return nil
}

// IssueRequest takes stock out for use or sale.
type IssueRequest struct {
	SKU     string  `json:"sku"`
	Qty     int64   `json:"qty"`
	Date    Date    `json:"date"`
	Purpose Purpose `json:"purpose"`
	// BatchID, if set, asks for one particular batch. If an earlier batch in
	// FEFO order could have been used, the issue is refused unless Override
	// says why — and the reason is kept in the ledger.
	BatchID  string `json:"batchId"`
	Override string `json:"override"`
	Note     string `json:"note"`
}

// Issue takes stock out. Without a batch it follows the pick plan exactly; it
// never issues part of a request, so a short pick is an error, not a surprise.
func (r *Register) Issue(req IssueRequest) ([]Movement, error) {
	if req.Date.Zero() {
		return nil, fmt.Errorf("the issue needs a date")
	}
	if req.Qty <= 0 {
		return nil, fmt.Errorf("the quantity must be at least 1")
	}
	plan, err := r.PlanPick(req.SKU, req.Qty, req.Date, req.Purpose)
	if err != nil {
		return nil, err
	}
	note := cleanText(req.Note, 200)

	if req.BatchID == "" {
		if plan.Short > 0 {
			return nil, fmt.Errorf("only %d of %d can be issued from batches that may be used: nothing was issued", req.Qty-plan.Short, req.Qty)
		}
		var out []Movement
		for _, line := range plan.Lines {
			out = append(out, r.take(line.BatchID, line.Qty, req.Date, MoveIssue, note, false))
		}
		return out, nil
	}

	i := r.batchIndex(req.BatchID)
	if i < 0 || r.Batches[i].SKU != plan.SKU {
		return nil, fmt.Errorf("no batch %s of %s", req.BatchID, plan.SKU)
	}
	b := r.Batches[i]
	it, _ := r.Item(b.SKU)
	if why := r.blockReason(b, req.Date, req.Purpose); why != "" {
		return nil, fmt.Errorf("batch %s cannot be issued: %s", b.ID, why)
	}
	if req.Qty > b.OnHand {
		return nil, fmt.Errorf("batch %s has only %d on hand", b.ID, b.OnHand)
	}
	// The batch FEFO would have used first is the plan's first line.
	outOfOrder := len(plan.Lines) > 0 && plan.Lines[0].BatchID != b.ID && strictlyEarlier(r.batchMust(plan.Lines[0].BatchID), b, it.Policy)
	reason := note
	if outOfOrder {
		override := cleanText(req.Override, 200)
		if override == "" {
			first := plan.Lines[0]
			return nil, fmt.Errorf("%s order says use batch %s (%s) before %s: give a reason to override", strings.ToUpper(string(it.Policy)), first.BatchID, describeDate(first.Expiry, first.Mark), b.ID)
		}
		reason = strings.TrimSpace("override: " + override + " " + note)
	}
	return []Movement{r.take(b.ID, req.Qty, req.Date, MoveIssue, reason, outOfOrder)}, nil
}

func (r *Register) batchMust(id string) Batch {
	b, _ := r.Batch(id)
	return b
}

func describeDate(d Date, mark DateMark) string {
	if d.Zero() {
		return "no date"
	}
	return string(mark) + " " + d.String()
}

// take removes qty from a batch and records the movement. The value is the
// drop in the batch's value, so a batch issued in pieces adds back to its cost
// exactly.
func (r *Register) take(id string, qty int64, on Date, kind, reason string, outOfOrder bool) Movement {
	i := r.batchIndex(id)
	b := &r.Batches[i]
	before := b.ValueOf(b.OnHand)
	b.OnHand -= qty
	value := before - b.ValueOf(b.OnHand)
	if b.OnHand == 0 {
		b.Hold, b.HoldWhy = false, ""
	}
	return r.record(Movement{Date: on, Kind: kind, SKU: b.SKU, BatchID: id, Qty: qty, ValueMinor: value, Reason: reason, OutOfOrder: outOfOrder})
}

// WriteOff removes spoiled, expired or damaged stock from a batch, with a
// reason. Expired and held stock can always be written off.
func (r *Register) WriteOff(id string, qty int64, on Date, reason string) (Movement, error) {
	i := r.batchIndex(id)
	if i < 0 {
		return Movement{}, fmt.Errorf("no batch %s", id)
	}
	if on.Zero() {
		return Movement{}, fmt.Errorf("the write-off needs a date")
	}
	reason = cleanText(reason, 200)
	if reason == "" {
		return Movement{}, fmt.Errorf("say why it is being written off — expired, spoiled, damaged")
	}
	if on.Before(r.Batches[i].Received) {
		return Movement{}, fmt.Errorf("batch %s was received on %s, after %s", id, r.Batches[i].Received, on)
	}
	if qty <= 0 || qty > r.Batches[i].OnHand {
		return Movement{}, fmt.Errorf("write off between 1 and %d from batch %s", r.Batches[i].OnHand, id)
	}
	return r.take(id, qty, on, MoveWriteOff, reason, false), nil
}

// SetHold quarantines a batch (a swollen can, a recall, a temperature
// excursion) or releases it. Held stock is never picked.
func (r *Register) SetHold(id string, hold bool, why string) (Batch, error) {
	i := r.batchIndex(id)
	if i < 0 {
		return Batch{}, fmt.Errorf("no batch %s", id)
	}
	why = cleanText(why, 200)
	if hold && why == "" {
		return Batch{}, fmt.Errorf("say why the batch is on hold")
	}
	if hold && r.Batches[i].OnHand == 0 {
		return Batch{}, fmt.Errorf("batch %s has nothing on hand to hold", id)
	}
	if !hold {
		why = ""
	}
	r.Batches[i].Hold, r.Batches[i].HoldWhy = hold, why
	return r.Batches[i], nil
}
