package stock

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// Date is a calendar day with no time and no zone. Every date in this tool is
// a day printed on a pack — "use by 14 Dec 2026" — and a clock or a zone has no
// business near it: comparing two instants parsed in different zones is the
// classic way to be a day out on an expiry.
type Date struct {
	Year  int
	Month time.Month
	Day   int
}

// ISO is the only format read or written: what an <input type="date"> sends
// and what a spreadsheet sorts correctly.
const ISO = "2006-01-02"

// NewDate normalises as it builds, so NewDate(2026, 2, 30) is 2 March.
func NewDate(year int, month time.Month, day int) Date {
	return fromTime(time.Date(year, month, day, 0, 0, 0, 0, time.UTC))
}

func fromTime(t time.Time) Date { return Date{Year: t.Year(), Month: t.Month(), Day: t.Day()} }

func (d Date) t() time.Time { return time.Date(d.Year, d.Month, d.Day, 0, 0, 0, 0, time.UTC) }

// Zero reports whether the date was never set — "no date on the pack".
func (d Date) Zero() bool { return d == Date{} }

// String renders YYYY-MM-DD, or "" for a date that was never set.
func (d Date) String() string {
	if d.Zero() {
		return ""
	}
	return d.t().Format(ISO)
}

// Before and After compare calendar days.
func (d Date) Before(o Date) bool { return d.t().Before(o.t()) }
func (d Date) After(o Date) bool  { return d.t().After(o.t()) }

// ParseDate reads YYYY-MM-DD and rejects a day that does not exist in its
// month. An empty string is the zero date: "no date" is a legitimate answer.
func ParseDate(raw string) (Date, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return Date{}, nil
	}
	t, err := time.ParseInLocation(ISO, raw, time.UTC)
	if err != nil || t.Format(ISO) != raw {
		return Date{}, fmt.Errorf("%q is not a real date in YYYY-MM-DD form", raw)
	}
	return fromTime(t), nil
}

// MustParseDate is for tests and literals, where a bad date is a bug.
func MustParseDate(raw string) Date {
	d, err := ParseDate(raw)
	if err != nil {
		panic(err)
	}
	return d
}

// MarshalJSON writes the ISO string, and the zero date as "".
func (d Date) MarshalJSON() ([]byte, error) { return json.Marshal(d.String()) }

// UnmarshalJSON reads the ISO string.
func (d *Date) UnmarshalJSON(raw []byte) error {
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return fmt.Errorf("could not read a date from %s", string(raw))
	}
	parsed, err := ParseDate(s)
	if err != nil {
		return err
	}
	*d = parsed
	return nil
}

// Today is the day on this machine, in its own zone: the kitchen's day.
func Today() Date {
	now := time.Now()
	return NewDate(now.Year(), now.Month(), now.Day())
}

// DaysBetween counts whole days from a to b, negative when b is earlier.
func DaysBetween(a, b Date) int {
	return int(b.t().Sub(a.t()).Hours() / 24)
}

// AddDays moves a date by whole days. The zero date stays zero.
func AddDays(d Date, days int) Date {
	if d.Zero() {
		return d
	}
	return fromTime(d.t().AddDate(0, 0, days))
}
