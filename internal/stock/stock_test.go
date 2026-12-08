package stock

import (
	"bytes"
	"strings"
	"testing"
)

var today = MustParseDate("2026-12-08")

func d(s string) Date { return MustParseDate(s) }

// fixture: milk (FEFO, use-by), sugar (FIFO, undated), biscuits (best-before).
func fixture(t *testing.T) *Register {
	t.Helper()
	r := New()
	for _, it := range []Item{
		{SKU: "MILK", Name: "Toned milk 500 ml", Unit: "pack", ShelfLifeDays: 3},
		{SKU: "SUGAR", Name: "Sugar 1 kg", Unit: "bag", Policy: FIFO},
		{SKU: "BISC", Name: "Butter biscuits", Unit: "pack", Mark: BestBefore},
	} {
		if _, err := r.PutItem(it); err != nil {
			t.Fatal(err)
		}
	}
	return r
}

func receive(t *testing.T, r *Register, b Batch) Batch {
	t.Helper()
	got, err := r.Receive(b, b.Received)
	if err != nil {
		t.Fatalf("receive %+v: %v", b, err)
	}
	return got
}

func TestParseDateRejectsImpossibleDays(t *testing.T) {
	for _, bad := range []string{"2026-02-30", "2027-02-29", "08/12/2026", "2026-13-01"} {
		if _, err := ParseDate(bad); err == nil {
			t.Errorf("%s parsed", bad)
		}
	}
	if got := DaysBetween(d("2028-02-28"), d("2028-03-01")); got != 2 {
		t.Errorf("leap year days = %d", got)
	}
	if got, _ := ParseDate(""); !got.Zero() {
		t.Error("empty date is not zero")
	}
}

func TestMoney(t *testing.T) {
	if got := Prorate(1000, 1, 3); got != 333 {
		t.Errorf("1000/3 = %d", got)
	}
	if got := Prorate(1000, 2, 3); got != 667 {
		t.Errorf("2000/3 = %d", got)
	}
	if got := PercentOf(1999, 50); got != 1000 {
		t.Errorf("half of 19.99 = %d", got)
	}
	cases := map[string]int64{"1,250.5": 125050, "₹99": 9900, "0.07": 7, "₱ 12.30": 1230, "-3.5": -350}
	for in, want := range cases {
		if got, err := ParseMinor(in); err != nil || got != want {
			t.Errorf("ParseMinor(%q) = %d, %v; want %d", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "1.234", "abc", "1e5", "12.3.4"} {
		if _, err := ParseMinor(bad); err == nil {
			t.Errorf("ParseMinor(%q) accepted", bad)
		}
	}
	if FormatMinor(123456) != "1234.56" || FormatMinor(-5) != "-0.05" {
		t.Error("FormatMinor")
	}
}

func TestReceiveRules(t *testing.T) {
	r := fixture(t)
	b := receive(t, r, Batch{SKU: "MILK", Mfg: d("2026-12-07"), Received: today, QtyIn: 10, CostMinor: 3000})
	if b.Expiry != d("2026-12-10") || b.Mark != UseBy || b.OnHand != 10 {
		t.Errorf("derived batch %+v", b)
	}
	errs := map[string]Batch{
		"no date":         {SKU: "BISC", QtyIn: 1, Received: today},
		"unknown item":    {SKU: "NOPE", QtyIn: 1, Expiry: d("2027-01-01")},
		"zero qty":        {SKU: "MILK", Expiry: d("2027-01-01")},
		"expiry < mfg":    {SKU: "MILK", QtyIn: 1, Mfg: d("2026-12-05"), Expiry: d("2026-12-01"), Received: d("2026-11-30")},
		"already expired": {SKU: "MILK", QtyIn: 1, Expiry: d("2026-12-07")},
		"made after recv": {SKU: "MILK", QtyIn: 1, Mfg: d("2026-12-09"), Expiry: d("2026-12-20")},
		"negative cost":   {SKU: "MILK", QtyIn: 1, Expiry: d("2026-12-20"), CostMinor: -1},
	}
	for name, in := range errs {
		if _, err := r.Receive(in, today); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	// An undated FIFO item is fine.
	if _, err := r.Receive(Batch{SKU: "SUGAR", QtyIn: 5}, today); err != nil {
		t.Error(err)
	}
}

func TestBatchIDsStayUniqueAfterDelete(t *testing.T) {
	r := fixture(t)
	a := receive(t, r, Batch{SKU: "SUGAR", QtyIn: 1, Received: today})
	b := receive(t, r, Batch{SKU: "SUGAR", QtyIn: 1, Received: today})
	if err := r.RemoveBatch(a.ID); err != nil {
		t.Fatal(err)
	}
	r.Normalise()
	c := receive(t, r, Batch{SKU: "SUGAR", QtyIn: 1, Received: today})
	if c.ID == b.ID {
		t.Fatalf("reused ID %s", c.ID)
	}
}

func TestFEFOPicksEarliestExpiryNotEarliestReceipt(t *testing.T) {
	r := fixture(t)
	late := receive(t, r, Batch{SKU: "MILK", Lot: "L-late", Expiry: d("2026-12-15"), Received: d("2026-12-01"), QtyIn: 10, CostMinor: 1000})
	soon := receive(t, r, Batch{SKU: "MILK", Lot: "L-soon", Expiry: d("2026-12-10"), Received: d("2026-12-05"), QtyIn: 4, CostMinor: 400})
	gone := receive(t, r, Batch{SKU: "MILK", Lot: "L-gone", Expiry: d("2026-12-07"), Received: d("2026-12-01"), QtyIn: 3, CostMinor: 300})
	held := receive(t, r, Batch{SKU: "MILK", Lot: "L-held", Expiry: d("2026-12-09"), Received: d("2026-12-02"), QtyIn: 2, CostMinor: 200})
	if _, err := r.SetHold(held.ID, true, "seal broken"); err != nil {
		t.Fatal(err)
	}

	plan, err := r.PlanPick("MILK", 6, today, ForUse)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Lines) != 2 || plan.Lines[0].BatchID != soon.ID || plan.Lines[0].Qty != 4 || plan.Lines[1].BatchID != late.ID || plan.Lines[1].Qty != 2 {
		t.Fatalf("plan %+v", plan.Lines)
	}
	if plan.Short != 0 || len(plan.Skipped) != 2 {
		t.Fatalf("short %d skipped %+v", plan.Short, plan.Skipped)
	}
	skipped := map[string]string{}
	for _, s := range plan.Skipped {
		skipped[s.BatchID] = s.Reason
	}
	if !strings.Contains(skipped[gone.ID], "use-by") || !strings.Contains(skipped[held.ID], "seal broken") {
		t.Errorf("skip reasons %v", skipped)
	}

	big, _ := r.PlanPick("MILK", 20, today, ForUse)
	if big.Short != 6 {
		t.Errorf("short = %d, want 6", big.Short)
	}
}

func TestExpiryDayIsStillGood(t *testing.T) {
	r := fixture(t)
	b := receive(t, r, Batch{SKU: "MILK", Expiry: today, Received: d("2026-12-06"), QtyIn: 2})
	if p, _ := r.PlanPick("MILK", 1, today, ForUse); len(p.Lines) != 1 || *p.Lines[0].DaysLeft != 0 {
		t.Errorf("on the date: %+v", p)
	}
	if p, _ := r.PlanPick("MILK", 1, AddDays(today, 1), ForUse); len(p.Lines) != 0 || p.Short != 1 {
		t.Errorf("day after: %+v", p)
	}
	if !b.Expired(AddDays(today, 1)) || b.Expired(today) {
		t.Error("Expired boundary")
	}
}

func TestFIFOPicksOldestReceipt(t *testing.T) {
	r := fixture(t)
	newer := receive(t, r, Batch{SKU: "SUGAR", Received: d("2026-12-05"), QtyIn: 5})
	older := receive(t, r, Batch{SKU: "SUGAR", Received: d("2026-11-20"), QtyIn: 5})
	p, _ := r.PlanPick("SUGAR", 7, today, ForUse)
	if p.Lines[0].BatchID != older.ID || p.Lines[1].BatchID != newer.ID || p.Lines[1].Qty != 2 {
		t.Errorf("fifo plan %+v", p.Lines)
	}
}

func TestBestBeforeBlockedUnlessAllowed(t *testing.T) {
	r := fixture(t)
	receive(t, r, Batch{SKU: "BISC", Expiry: d("2026-12-07"), Received: d("2026-11-01"), QtyIn: 5})
	if p, _ := r.PlanPick("BISC", 1, today, ForUse); p.Short != 1 || !strings.Contains(p.Skipped[0].Reason, "best-before") {
		t.Errorf("blocked plan %+v", p)
	}
	r.Settings.AllowPastBestBefore = true
	if p, _ := r.PlanPick("BISC", 1, today, ForUse); p.Short != 0 {
		t.Errorf("allowed plan %+v", p)
	}
	// A use-by batch is never allowed, whatever the setting.
	receive(t, r, Batch{SKU: "MILK", Expiry: d("2026-12-07"), Received: d("2026-12-05"), QtyIn: 5})
	if p, _ := r.PlanPick("MILK", 1, today, ForUse); p.Short != 1 {
		t.Errorf("use-by plan %+v", p)
	}
}

func TestDispatchMinimumShelfLife(t *testing.T) {
	r := fixture(t)
	r.Settings.DispatchMinPercent = 50
	short := receive(t, r, Batch{SKU: "BISC", Mfg: d("2026-09-08"), Expiry: d("2027-01-07"), Received: d("2026-09-10"), QtyIn: 5}) // 30 of 121 days left
	long := receive(t, r, Batch{SKU: "BISC", Mfg: d("2026-12-01"), Expiry: d("2027-04-01"), Received: d("2026-12-02"), QtyIn: 5})
	if pct := short.RemainingPercent(today); pct != 24 {
		t.Errorf("remaining %d%%", pct)
	}
	use, _ := r.PlanPick("BISC", 1, today, ForUse)
	if use.Lines[0].BatchID != short.ID {
		t.Error("kitchen use should still take the short-dated batch first")
	}
	ship, _ := r.PlanPick("BISC", 1, today, ForDispatch)
	if ship.Lines[0].BatchID != long.ID || len(ship.Skipped) != 1 {
		t.Errorf("dispatch plan %+v", ship)
	}
}

func TestIssueFollowsPlanAndValuesAddUp(t *testing.T) {
	r := fixture(t)
	a := receive(t, r, Batch{SKU: "MILK", Expiry: d("2026-12-10"), Received: d("2026-12-06"), QtyIn: 3, CostMinor: 1000})
	b := receive(t, r, Batch{SKU: "MILK", Expiry: d("2026-12-12"), Received: d("2026-12-06"), QtyIn: 3, CostMinor: 999})
	var total int64
	for i := 0; i < 3; i++ {
		moves, err := r.Issue(IssueRequest{SKU: "MILK", Qty: 2, Date: today})
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range moves {
			total += m.ValueMinor
		}
	}
	if total != 1999 {
		t.Errorf("issued value %d, want 1999 — pieces must add up to cost", total)
	}
	if x, _ := r.Batch(a.ID); x.OnHand != 0 {
		t.Error("a not empty")
	}
	if x, _ := r.Batch(b.ID); x.OnHand != 0 {
		t.Error("b not empty")
	}
	if _, err := r.Issue(IssueRequest{SKU: "MILK", Qty: 1, Date: today}); err == nil {
		t.Error("issued from nothing")
	}
}

func TestShortIssueChangesNothing(t *testing.T) {
	r := fixture(t)
	a := receive(t, r, Batch{SKU: "MILK", Expiry: d("2026-12-10"), Received: today, QtyIn: 3})
	before := len(r.Movements)
	if _, err := r.Issue(IssueRequest{SKU: "MILK", Qty: 4, Date: today}); err == nil {
		t.Fatal("short issue accepted")
	}
	if x, _ := r.Batch(a.ID); x.OnHand != 3 || len(r.Movements) != before {
		t.Error("short issue changed stock")
	}
}

func TestIssueOutOfOrderNeedsReason(t *testing.T) {
	r := fixture(t)
	first := receive(t, r, Batch{SKU: "MILK", Expiry: d("2026-12-10"), Received: today, QtyIn: 3})
	later := receive(t, r, Batch{SKU: "MILK", Expiry: d("2026-12-12"), Received: today, QtyIn: 3})
	twin := receive(t, r, Batch{SKU: "MILK", Expiry: d("2026-12-10"), Received: today, QtyIn: 3})

	_, err := r.Issue(IssueRequest{SKU: "MILK", Qty: 1, Date: today, BatchID: later.ID})
	if err == nil || !strings.Contains(err.Error(), first.ID) {
		t.Fatalf("out-of-order issue: %v", err)
	}
	moves, err := r.Issue(IssueRequest{SKU: "MILK", Qty: 1, Date: today, BatchID: later.ID, Override: "customer asked for the longer date"})
	if err != nil || !moves[0].OutOfOrder || !strings.Contains(moves[0].Reason, "customer asked") {
		t.Fatalf("override: %v %+v", err, moves)
	}
	// Same date as the head of the queue: interchangeable, no reason needed.
	if moves, err := r.Issue(IssueRequest{SKU: "MILK", Qty: 1, Date: today, BatchID: twin.ID}); err != nil || moves[0].OutOfOrder {
		t.Fatalf("same-date issue: %v", err)
	}
	if _, err := r.Issue(IssueRequest{SKU: "MILK", Qty: 9, Date: today, BatchID: first.ID}); err == nil {
		t.Error("issued more than on hand")
	}
}

func TestExpiredBatchCannotBeIssuedEvenByName(t *testing.T) {
	r := fixture(t)
	b := receive(t, r, Batch{SKU: "MILK", Expiry: d("2026-12-07"), Received: d("2026-12-05"), QtyIn: 3})
	if _, err := r.Issue(IssueRequest{SKU: "MILK", Qty: 1, Date: today, BatchID: b.ID, Override: "please"}); err == nil {
		t.Fatal("expired stock issued")
	}
	m, err := r.WriteOff(b.ID, 3, today, "expired")
	if err != nil || m.Kind != MoveWriteOff {
		t.Fatal(err)
	}
	if _, err := r.WriteOff(b.ID, 1, today, "again"); err == nil {
		t.Error("wrote off below zero")
	}
	if err := r.RemoveBatch(b.ID); err == nil {
		t.Error("removed a batch with history")
	}
}

func TestWriteOffAndHoldValidation(t *testing.T) {
	r := fixture(t)
	b := receive(t, r, Batch{SKU: "MILK", Expiry: d("2026-12-20"), Received: today, QtyIn: 3, CostMinor: 900})
	if _, err := r.WriteOff(b.ID, 1, today, " "); err == nil {
		t.Error("write-off without reason")
	}
	if m, _ := r.WriteOff(b.ID, 1, today, "dented"); m.ValueMinor != 300 {
		t.Errorf("write-off value %d", m.ValueMinor)
	}
	if _, err := r.SetHold(b.ID, true, ""); err == nil {
		t.Error("hold without reason")
	}
	if _, err := r.SetHold(b.ID, true, "recall notice"); err != nil {
		t.Fatal(err)
	}
	if x, _ := r.SetHold(b.ID, false, "ignored"); x.Hold || x.HoldWhy != "" {
		t.Error("release kept reason")
	}
	if err := r.RemoveItem("MILK"); err == nil {
		t.Error("removed an item with stock")
	}
}

func TestProjectionAtRisk(t *testing.T) {
	r := fixture(t)
	r.Settings.UsageWindowDays = 28
	// 56 packs used in the last 28 days of a long-dated batch: 2 a day.
	old := receive(t, r, Batch{SKU: "BISC", Expiry: d("2027-06-01"), Received: d("2026-11-01"), QtyIn: 56})
	for day := 0; day < 28; day++ {
		if _, err := r.Issue(IssueRequest{SKU: "BISC", Qty: 2, Date: AddDays(today, -day), BatchID: old.ID}); err != nil {
			t.Fatal(err)
		}
	}
	a := receive(t, r, Batch{SKU: "BISC", Expiry: d("2026-12-10"), Received: d("2026-12-01"), QtyIn: 10})  // days 0..2 → 6 used
	b := receive(t, r, Batch{SKU: "BISC", Expiry: d("2026-12-28"), Received: d("2026-12-01"), QtyIn: 20})  // days 3..12 → 20 used
	c := receive(t, r, Batch{SKU: "BISC", Expiry: d("2027-01-02"), Received: d("2026-12-01"), QtyIn: 100}) // days 13..25 → 26 used
	proj := r.Projection("BISC", today)
	if proj[a.ID] != 4 || proj[b.ID] != 0 || proj[c.ID] != 74 {
		t.Fatalf("projection %v", proj)
	}

	acts := r.Actions(today)
	kinds := map[string]Action{}
	for _, x := range acts {
		kinds[x.BatchID] = x
	}
	if k := kinds[a.ID]; k.Kind != ActMarkDown || k.Qty != 4 || k.PercentOff != 25 {
		t.Errorf("a action %+v", k)
	}
	if k := kinds[c.ID]; k.Kind != ActMarkDown || k.Qty != 74 || k.PercentOff != 25 {
		t.Errorf("c action %+v (mildest rung when outside the ladder)", k)
	}
	if _, ok := kinds[b.ID]; ok {
		t.Errorf("b should need nothing: %+v", kinds[b.ID])
	}
}

func TestNoUsageMeansNoProjection(t *testing.T) {
	r := fixture(t)
	receive(t, r, Batch{SKU: "MILK", Expiry: d("2026-12-09"), Received: today, QtyIn: 5})
	if r.Projection("MILK", today) != nil {
		t.Error("projected from no usage")
	}
	acts := r.Actions(today)
	if len(acts) != 1 || acts[0].Kind != ActMarkDown || acts[0].PercentOff != 50 || acts[0].Qty != 5 {
		t.Errorf("ladder-only markdown %+v", acts)
	}
}

func TestDailyActionList(t *testing.T) {
	r := fixture(t)
	expired := receive(t, r, Batch{SKU: "MILK", Expiry: d("2026-12-07"), Received: d("2026-12-05"), QtyIn: 2, CostMinor: 200})
	near := receive(t, r, Batch{SKU: "MILK", Expiry: d("2026-12-13"), Received: d("2026-12-06"), QtyIn: 2, CostMinor: 200})
	notFirst := receive(t, r, Batch{SKU: "MILK", Expiry: d("2026-12-14"), Received: d("2026-12-06"), QtyIn: 2, CostMinor: 200})
	held := receive(t, r, Batch{SKU: "BISC", Expiry: d("2027-03-01"), Received: d("2026-12-01"), QtyIn: 2, CostMinor: 100})
	r.SetHold(held.ID, true, "pest sighting")
	stale := receive(t, r, Batch{SKU: "SUGAR", Received: d("2026-09-01"), QtyIn: 4, CostMinor: 4000})

	acts := r.Actions(today)
	got := []string{}
	for _, a := range acts {
		got = append(got, a.Kind+":"+a.BatchID)
	}
	want := []string{ActPull + ":" + expired.ID, ActUseFirst + ":" + near.ID, ActHold + ":" + held.ID, ActDeadStock + ":" + stale.ID}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("actions\n got %v\nwant %v", got, want)
	}
	_ = notFirst

	ds := r.DeadStockOn(today)
	if ds.ExpiredMinor != 200 || ds.NoMoveMinor != 4000 || ds.DeadMinor != 4200 || ds.HoldMinor != 100 || ds.OnHandMinor != 4700 {
		t.Errorf("dead stock %+v", ds)
	}
	if len(ds.Rows) != 2 || ds.Rows[0].SKU != "SUGAR" {
		t.Errorf("rows %+v", ds.Rows)
	}

	views := r.Views(today)
	if views[0].ID != expired.ID || views[0].Status != StatusExpired {
		t.Errorf("worst first: %+v", views[0])
	}
	for _, v := range views {
		if v.ID == near.ID && v.Rank != 1 {
			t.Errorf("near rank %d", v.Rank)
		}
		if v.ID == expired.ID && v.Rank != 0 {
			t.Errorf("expired batch ranked %d", v.Rank)
		}
	}
}

func TestStaleClearsWhenItemMoves(t *testing.T) {
	r := fixture(t)
	b := receive(t, r, Batch{SKU: "SUGAR", Received: d("2026-09-01"), QtyIn: 4})
	if !r.stale(b, today) {
		t.Fatal("not stale")
	}
	r.Issue(IssueRequest{SKU: "SUGAR", Qty: 1, Date: d("2026-12-01")})
	b, _ = r.Batch(b.ID)
	if r.stale(b, today) {
		t.Error("still stale after an issue")
	}
}

func TestLadderAndSettings(t *testing.T) {
	s := Settings{Ladder: []Markdown{{WithinDays: 1, PercentOff: 50}, {WithinDays: 3, PercentOff: 25}}}
	for days, want := range map[int]int{-1: 0, 0: 50, 1: 50, 2: 25, 3: 25, 4: 0} {
		if got := s.LadderPercent(days); got != want {
			t.Errorf("LadderPercent(%d) = %d, want %d", days, got, want)
		}
	}
	if ValidateSettings(Settings{DispatchMinPercent: 101}) == nil || ValidateSettings(Settings{Ladder: []Markdown{{WithinDays: 2, PercentOff: 0}}}) == nil || ValidateSettings(Settings{Currency: "USD"}) == nil {
		t.Error("bad settings accepted")
	}
	if err := ValidateSettings(New().Settings); err != nil {
		t.Error(err)
	}
}

func TestItemValidation(t *testing.T) {
	r := New()
	for _, bad := range []Item{{SKU: "", Name: "x"}, {SKU: "has space", Name: "x"}, {SKU: "A", Name: ""}, {SKU: "A", Name: "x", Policy: "lifo"}, {SKU: "A", Name: "x", Mark: "sell-by"}} {
		if _, err := r.PutItem(bad); err == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
	it, err := r.PutItem(Item{SKU: "PANEER", Name: "  Paneer   200 g "})
	if err != nil || it.Name != "Paneer 200 g" || it.Unit != "pcs" || it.Policy != FEFO || it.Mark != UseBy {
		t.Errorf("%+v %v", it, err)
	}
}

func TestCSVEscapesFormulas(t *testing.T) {
	r := fixture(t)
	receive(t, r, Batch{SKU: "MILK", Lot: "=HYPERLINK(1)", Expiry: d("2026-12-20"), Received: today, QtyIn: 1, CostMinor: 150})
	var buf bytes.Buffer
	if err := WriteBatchesCSV(&buf, r.Views(today)); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), "'=HYPERLINK") || !strings.Contains(buf.String(), "1.50") {
		t.Errorf("csv:\n%s", buf.String())
	}
	buf.Reset()
	if err := WriteActionsCSV(&buf, r.Actions(today)); err != nil || !strings.HasPrefix(buf.String(), "priority,action") {
		t.Errorf("actions csv %v %q", err, buf.String())
	}
}

func TestNothingLeavesBeforeItArrives(t *testing.T) {
	r := fixture(t)
	b := receive(t, r, Batch{SKU: "MILK", Expiry: d("2026-12-20"), Received: today, QtyIn: 3})
	if _, err := r.Issue(IssueRequest{SKU: "MILK", Qty: 1, Date: AddDays(today, -1)}); err == nil {
		t.Error("issued the day before receipt")
	}
	if _, err := r.Issue(IssueRequest{SKU: "MILK", Qty: 1, Date: AddDays(today, -1), BatchID: b.ID}); err == nil {
		t.Error("issued a named batch the day before receipt")
	}
	if _, err := r.WriteOff(b.ID, 1, AddDays(today, -1), "spoiled"); err == nil {
		t.Error("wrote off the day before receipt")
	}
}

func TestStaleOutranksUseFirst(t *testing.T) {
	r := fixture(t)
	r.Items[0].NearDays = 30 // BISC sorts first
	b := receive(t, r, Batch{SKU: "BISC", Expiry: d("2026-12-28"), Received: d("2026-09-01"), QtyIn: 5})
	acts := r.Actions(today)
	if len(acts) != 1 || acts[0].BatchID != b.ID || acts[0].Kind != ActDeadStock {
		t.Fatalf("%+v", acts)
	}
}
