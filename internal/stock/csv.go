package stock

import (
	"encoding/csv"
	"io"
	"strconv"
	"strings"
)

// safeCell stops a spreadsheet from treating a typed lot number or note that
// starts with = + - @ as a formula when the CSV is opened.
func safeCell(s string) string {
	if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
		return "'" + s
	}
	return s
}

func optDays(d *int) string {
	if d == nil {
		return ""
	}
	return strconv.Itoa(*d)
}

// WriteBatchesCSV writes the batch register as it stands on a day, in the
// same worst-first order as the screen.
func WriteBatchesCSV(w io.Writer, views []BatchView) error {
	out := csv.NewWriter(w)
	_ = out.Write([]string{"batch", "sku", "item", "lot", "supplier", "location", "mfg", "date_on_pack", "date_mark", "received", "days_left", "remaining_shelf_life_pct", "status", "pick_rank", "qty_in", "on_hand", "unit", "value", "at_risk_qty", "at_risk_value", "hold_reason"})
	for _, v := range views {
		pct, risk, riskValue, rank := "", "", "", ""
		if v.RemainingPct >= 0 {
			pct = strconv.Itoa(v.RemainingPct)
		}
		if v.AtRisk >= 0 {
			risk, riskValue = strconv.FormatInt(v.AtRisk, 10), FormatMinor(v.AtRiskMinor)
		}
		if v.Rank > 0 {
			rank = strconv.Itoa(v.Rank)
		}
		_ = out.Write([]string{v.ID, v.SKU, safeCell(v.Name), safeCell(v.Lot), safeCell(v.Supplier), safeCell(v.Location), v.Mfg.String(), v.Expiry.String(), string(v.Mark), v.Received.String(), optDays(v.DaysLeft), pct, string(v.Status), rank, strconv.FormatInt(v.QtyIn, 10), strconv.FormatInt(v.OnHand, 10), safeCell(v.Unit), FormatMinor(v.ValueMinor), risk, riskValue, safeCell(v.HoldWhy)})
	}
	out.Flush()
	return out.Error()
}

// WriteActionsCSV writes the daily action list, ready to print or share.
func WriteActionsCSV(w io.Writer, actions []Action) error {
	out := csv.NewWriter(w)
	_ = out.Write([]string{"priority", "action", "sku", "item", "batch", "lot", "location", "date_on_pack", "days_left", "qty", "unit", "value", "percent_off", "why"})
	for _, a := range actions {
		pct := ""
		if a.PercentOff > 0 {
			pct = strconv.Itoa(a.PercentOff)
		}
		_ = out.Write([]string{strconv.Itoa(a.Priority), a.Kind, a.SKU, safeCell(a.Name), a.BatchID, safeCell(a.Lot), safeCell(a.Location), a.Expiry.String(), optDays(a.DaysLeft), strconv.FormatInt(a.Qty, 10), safeCell(a.Unit), FormatMinor(a.ValueMinor), pct, safeCell(a.Why)})
	}
	out.Flush()
	return out.Error()
}
