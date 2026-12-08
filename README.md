# FIFO/FEFO Batch & Expiry Inventory

A free, single-binary stock register for small food businesses. Every delivery is booked in as a **batch** with the dates printed on the pack; stock leaves **first-expired-first-out**; and each morning the tool gives one list — **take this off the shelf, mark this down now, use this first** — with the money tied up in dead stock beside it.

Part of [Open MSME](https://sreenivas-sadhu-prabhakara.github.io/openmsme/) — open-source tools for micro and small businesses in India and the Philippines. Explainer: <https://sreenivas-sadhu-prabhakara.github.io/fifo-fefo-batch-expiry-inventory/>

It runs on your own machine, serves a small web interface from the binary, and keeps everything in one local JSON file. It makes no outbound network connection.

## What it does

- **Stock by batch.** Lot, supplier, location, manufacturing date, the date on the pack, and whether that date is *use-by/expiry* or *best-before*. If only a manufacturing date is printed, the expiry is worked out from the item's shelf life. A batch already past its date on arrival is refused at the door.
- **FEFO picking, enforced.** Ask for a quantity and get the batches to take it from, earliest date first (undated items go FIFO, oldest receipt first). Expired, held, not-yet-received and — for dispatch — too-short-dated batches are stepped over with the reason. Issues are all-or-nothing. Choosing a later-dated batch by hand is refused unless you give a reason, and the reason is kept in the ledger flagged *out of order*.
- **Near-expiry alerts.** Each batch is *expired*, *past best-before*, *on hold*, *mark down*, *near expiry*, *in date* or *undated*, from a near-expiry window (per item or business-wide) and a markdown ladder.
- **Will it sell in time?** From the last 28 days of issues, the tool projects how much of each batch will still be on the shelf when its date passes, drawing stock in picking order — exact integer arithmetic, no floats.
- **Dead-stock value.** Stock past its date + stock of items not issued for 60 days = dead stock; stock projected to date before it sells is shown as *at risk*; write-offs over the usage window are totalled. All in paise or centavos.
- **The daily action list.** Take off the shelf · mark down now (with the per cent off and the quantity that will not sell) · use first · decide on held stock · not moving. Print it or download it as CSV; look ahead to any day.
- **Ledger, holds, write-offs.** Append-only movements with values that add back exactly to each batch's cost; quarantine a batch with a reason; write off with a reason.

### Worked example

270 packs of milk used in 28 days (about 9.6 a day). On 8 December:

```
batch  use by          on hand  left on its date  action
B0002  07 Dec               6   —                 take off the shelf, write off
B0001  08 Dec (today)      30   21                mark down 50%
B0003  09 Dec              30   20                mark down 50%
B0004  11 Dec              30   11                mark down 25%
```

Issuing 35 packs takes 30 from B0001 and 5 from B0003; B0002 is stepped over as past its use-by date.

## Who it's for

Cafes, cloud kitchens, tiffin services and small packaged-food units in India and the Philippines — anyone whose stock has a date on it and whose spoilage is coming out of the margin.

## The named rules it implements

| What the tool does | Where it comes from |
| --- | --- |
| A use-by/expiry date is a hard limit: past it, stock is never picked (no override) and can only be written off | India: Food Safety and Standards (Labelling and Display) Regulations, 2020, under the Food Safety and Standards Act, 2006 — prepackaged food carries a date of manufacture or packing and an "Expiry/Use by" date. Philippines: Consumer Act of the Philippines (Republic Act No. 7394) labelling provisions and the FDA's labelling rules for prepackaged food; Food Safety Act of 2013 (Republic Act No. 10611) |
| Use-by and best-before are different dates; best-before stock is blocked after its date by default (switchable) | Codex General Standard for the Labelling of Pre-packaged Foods (CXS 1-1985); the 2020 FSS labelling regulations allow "Best before" in addition to the mandatory expiry/use-by date |
| The date on the pack is the last good day | Plain reading of "use by" / "best before" |
| FEFO for dated goods, FIFO for undated | Stock-rotation practice, not a statute |
| Minimum remaining shelf life for dispatch | **No figure shipped** — a setting, 0 (off), for what your buyer or platform requires. Check current rules |

Every other number — near-expiry window (7 days), markdown ladder (50% within 1 day, 25% within 3), usage window (28 days), dead-stock window (60 days) — is this tool's convention and editable in Settings.

## Install and run

Requires Go 1.25+. Standard library only.

```sh
git clone https://github.com/Sreenivas-Sadhu-Prabhakara/fifo-fefo-batch-expiry-inventory
cd fifo-fefo-batch-expiry-inventory
go build
./fifo-fefo-batch-expiry-inventory -addr 127.0.0.1:8080 -data ./fifo-fefo-batch-expiry-inventory-data.json
```

Open <http://127.0.0.1:8080>. The data file is written atomically with owner-only permissions; back it up like any business record.

Checks:

```sh
gofmt -l .        # prints nothing
go vet ./...
go test ./...
```

Layout: `main.go` (flags), `server.go` (stdlib JSON API + embedded `web/`), `store.go` (one JSON file, atomic write), `internal/stock/` (pure logic and tests), `web/` (interface), `docs/` (this tool's Pages explainer).

## Scope and accuracy

What it does **not** do:

- It does not decide whether food is safe. It knows only the dates you typed; a date keyed wrongly stays wrong.
- No barcode/GS1 scanning, no temperature logging, no supplier recall feed, no accounting or GST/VAT postings, no multi-outlet transfers, no CSV import (CSV export only).
- The projection assumes use carries on at the recent average rate, spread evenly over days. Weekly peaks, events and menu changes are not modelled. With no issues in the window there is no projection, and markdowns follow the date ladder alone.
- Quantities are whole numbers of the item's unit — count grams or millilitres if you need finer than packs.
- Costs are per batch (landed cost of the whole batch); values of part-batches are pro-rated and rounded half up, with every movement adding back to the batch's cost exactly.
- Markdown percentages are suggestions; the tool does not reprice anything or record the markdown sale itself — issue the stock as usual.
- Decisions made for this build: an issue dated before a batch was received is refused; a batch booked in by mistake can be deleted only while nothing has been issued or written off from it; an out-of-order issue is allowed only between in-date, unheld batches; a stale (not-moving) batch is reported as *not moving* rather than *use first*.

Not legal advice. Confirm labelling and date-marking requirements with FSSAI or the Philippine FDA.

MIT licensed.
