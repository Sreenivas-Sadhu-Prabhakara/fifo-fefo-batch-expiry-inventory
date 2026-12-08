package main

import (
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"strconv"
	"strings"

	"github.com/sreenivas-sadhu-prabhakara/fifo-fefo-batch-expiry-inventory/internal/stock"
)

// maxBodyBytes caps every request body; the interface never sends much.
const maxBodyBytes = 1 << 20

// Server wires the local web interface and the JSON API over one Store. It is
// all same-origin on the loopback address, with no outbound request of any kind.
type Server struct {
	store *Store
	ui    fs.FS
	mux   *http.ServeMux
}

// NewServer builds the router.
func NewServer(store *Store, ui fs.FS) *Server {
	s := &Server{store: store, ui: ui, mux: http.NewServeMux()}
	s.mux.Handle("GET /", http.FileServerFS(ui))
	s.mux.HandleFunc("GET /api/state", s.handleState)
	s.mux.HandleFunc("GET /api/pick", s.handlePick)
	s.mux.HandleFunc("GET /api/movements", s.handleMovements)
	s.mux.HandleFunc("GET /api/batches.csv", s.handleBatchesCSV)
	s.mux.HandleFunc("GET /api/actions.csv", s.handleActionsCSV)
	s.mux.HandleFunc("PUT /api/item", s.handlePutItem)
	s.mux.HandleFunc("DELETE /api/item", s.handleDeleteItem)
	s.mux.HandleFunc("POST /api/receive", s.handleReceive)
	s.mux.HandleFunc("POST /api/issue", s.handleIssue)
	s.mux.HandleFunc("POST /api/writeoff", s.handleWriteOff)
	s.mux.HandleFunc("PUT /api/hold", s.handleHold)
	s.mux.HandleFunc("DELETE /api/batch", s.handleDeleteBatch)
	s.mux.HandleFunc("PUT /api/settings", s.handleSettings)
	return s
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Cache-Control", "no-store")
	// A page in another tab cannot write here: a cross-site form post or
	// fetch carries a foreign Origin, and every write is refused for it.
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		if origin := r.Header.Get("Origin"); origin != "" && origin != "http://"+r.Host {
			writeError(w, http.StatusForbidden, fmt.Errorf("cross-origin write refused"))
			return
		}
	}
	s.mux.ServeHTTP(w, r)
}

// ---------- reads ----------

type stateResponse struct {
	Today     stock.Date        `json:"today"`
	AsOf      stock.Date        `json:"asOf"`
	DataFile  string            `json:"dataFile"`
	Settings  stock.Settings    `json:"settings"`
	Items     []stock.Item      `json:"items"`
	Batches   []stock.BatchView `json:"batches"`
	Actions   []stock.Action    `json:"actions"`
	DeadStock stock.DeadStock   `json:"deadStock"`
}

func (s *Server) handleState(w http.ResponseWriter, r *http.Request) {
	asOf, err := asOfParam(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	out := stateResponse{Today: stock.Today(), AsOf: asOf, DataFile: s.store.Path()}
	s.store.Read(func(reg *stock.Register) {
		out.Settings = reg.Settings
		out.Items = append([]stock.Item{}, reg.Items...)
		out.Batches = reg.Views(asOf)
		out.Actions = reg.Actions(asOf)
		out.DeadStock = reg.DeadStockOn(asOf)
	})
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handlePick(w http.ResponseWriter, r *http.Request) {
	asOf, err := asOfParam(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	q := r.URL.Query()
	qty, err := strconv.ParseInt(strings.TrimSpace(q.Get("qty")), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, fmt.Errorf("%q is not a whole quantity", q.Get("qty")))
		return
	}
	var plan stock.PickPlan
	s.store.Read(func(reg *stock.Register) {
		plan, err = reg.PlanPick(q.Get("sku"), qty, asOf, stock.Purpose(q.Get("purpose")))
	})
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, plan)
}

// movementLimit keeps the ledger view to a screenful; the data file has all.
const movementLimit = 300

func (s *Server) handleMovements(w http.ResponseWriter, r *http.Request) {
	sku := strings.TrimSpace(r.URL.Query().Get("sku"))
	out := []stock.Movement{}
	s.store.Read(func(reg *stock.Register) {
		for i := len(reg.Movements) - 1; i >= 0 && len(out) < movementLimit; i-- {
			if m := reg.Movements[i]; sku == "" || m.SKU == sku {
				out = append(out, m)
			}
		}
	})
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleBatchesCSV(w http.ResponseWriter, r *http.Request) {
	asOf, err := asOfParam(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	var views []stock.BatchView
	s.store.Read(func(reg *stock.Register) { views = reg.Views(asOf) })
	csvHeaders(w, "batches-"+asOf.String()+".csv")
	_ = stock.WriteBatchesCSV(w, views)
}

func (s *Server) handleActionsCSV(w http.ResponseWriter, r *http.Request) {
	asOf, err := asOfParam(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	var actions []stock.Action
	s.store.Read(func(reg *stock.Register) { actions = reg.Actions(asOf) })
	csvHeaders(w, "action-list-"+asOf.String()+".csv")
	_ = stock.WriteActionsCSV(w, actions)
}

func csvHeaders(w http.ResponseWriter, name string) {
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
}

// ---------- writes ----------

func (s *Server) handlePutItem(w http.ResponseWriter, r *http.Request) {
	var in stock.Item
	if err := decodeBody(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	var saved stock.Item
	s.write(w, func(reg *stock.Register) (any, error) {
		var err error
		saved, err = reg.PutItem(in)
		return saved, err
	})
}

func (s *Server) handleDeleteItem(w http.ResponseWriter, r *http.Request) {
	sku := r.URL.Query().Get("sku")
	s.write(w, func(reg *stock.Register) (any, error) {
		return map[string]string{"removed": sku}, reg.RemoveItem(sku)
	})
}

// receiveRequest carries the cost as typed — "1,250.50" — so the amount is
// read exactly here and never passes through a binary float in the browser.
type receiveRequest struct {
	SKU      string         `json:"sku"`
	Lot      string         `json:"lot"`
	Supplier string         `json:"supplier"`
	Location string         `json:"location"`
	Mfg      stock.Date     `json:"mfg"`
	Expiry   stock.Date     `json:"expiry"`
	Mark     stock.DateMark `json:"mark"`
	Received stock.Date     `json:"received"`
	Qty      int64          `json:"qty"`
	Cost     string         `json:"cost"`
}

func (s *Server) handleReceive(w http.ResponseWriter, r *http.Request) {
	var in receiveRequest
	if err := decodeBody(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	cost := int64(0)
	if strings.TrimSpace(in.Cost) != "" {
		var err error
		if cost, err = stock.ParseMinor(in.Cost); err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
	}
	s.write(w, func(reg *stock.Register) (any, error) {
		return reg.Receive(stock.Batch{SKU: in.SKU, Lot: in.Lot, Supplier: in.Supplier, Location: in.Location,
			Mfg: in.Mfg, Expiry: in.Expiry, Mark: in.Mark, Received: in.Received, QtyIn: in.Qty, CostMinor: cost}, stock.Today())
	})
}

func (s *Server) handleIssue(w http.ResponseWriter, r *http.Request) {
	var in stock.IssueRequest
	if err := decodeBody(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if in.Date.Zero() {
		in.Date = stock.Today()
	}
	s.write(w, func(reg *stock.Register) (any, error) { return reg.Issue(in) })
}

type writeOffRequest struct {
	BatchID string     `json:"batchId"`
	Qty     int64      `json:"qty"`
	Date    stock.Date `json:"date"`
	Reason  string     `json:"reason"`
}

func (s *Server) handleWriteOff(w http.ResponseWriter, r *http.Request) {
	var in writeOffRequest
	if err := decodeBody(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if in.Date.Zero() {
		in.Date = stock.Today()
	}
	s.write(w, func(reg *stock.Register) (any, error) { return reg.WriteOff(in.BatchID, in.Qty, in.Date, in.Reason) })
}

type holdRequest struct {
	BatchID string `json:"batchId"`
	Hold    bool   `json:"hold"`
	Reason  string `json:"reason"`
}

func (s *Server) handleHold(w http.ResponseWriter, r *http.Request) {
	var in holdRequest
	if err := decodeBody(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	s.write(w, func(reg *stock.Register) (any, error) { return reg.SetHold(in.BatchID, in.Hold, in.Reason) })
}

func (s *Server) handleDeleteBatch(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("id")
	s.write(w, func(reg *stock.Register) (any, error) {
		return map[string]string{"removed": id}, reg.RemoveBatch(id)
	})
}

func (s *Server) handleSettings(w http.ResponseWriter, r *http.Request) {
	var in stock.Settings
	if err := decodeBody(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	s.write(w, func(reg *stock.Register) (any, error) {
		if err := stock.ValidateSettings(in); err != nil {
			return nil, err
		}
		in.Business = strings.TrimSpace(in.Business)
		if in.Ladder == nil {
			in.Ladder = []stock.Markdown{} // an empty ladder is a choice, not "use the default"
		}
		reg.Settings = in
		reg.Normalise()
		return reg.Settings, nil
	})
}

// write runs one change under the store's lock and answers with its result.
// A domain error is the caller's mistake (400); the file failing to save is
// ours (500) — the store keeps the old file intact either way.
func (s *Server) write(w http.ResponseWriter, fn func(reg *stock.Register) (any, error)) {
	var result any
	var domainErr error
	err := s.store.Write(func(reg *stock.Register) error {
		result, domainErr = fn(reg)
		return domainErr
	})
	switch {
	case domainErr != nil:
		writeError(w, http.StatusBadRequest, domainErr)
	case err != nil:
		writeError(w, http.StatusInternalServerError, err)
	default:
		writeJSON(w, http.StatusOK, result)
	}
}

// ---------- plumbing ----------

// asOfParam is the day being asked about: today unless the owner looks ahead
// ("what will need marking down on Saturday?") or back.
func asOfParam(r *http.Request) (stock.Date, error) {
	parsed, err := stock.ParseDate(r.URL.Query().Get("asOf"))
	if err != nil || !parsed.Zero() {
		return parsed, err
	}
	return stock.Today(), nil
}

func decodeBody(r *http.Request, target any) error {
	decoder := json.NewDecoder(io.LimitReader(r.Body, maxBodyBytes))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return fmt.Errorf("could not read the request: %w", err)
	}
	return nil
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeError(w http.ResponseWriter, status int, err error) {
	writeJSON(w, status, map[string]string{"error": err.Error()})
}
