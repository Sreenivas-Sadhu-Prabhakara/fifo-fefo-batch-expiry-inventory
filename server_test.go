package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/sreenivas-sadhu-prabhakara/fifo-fefo-batch-expiry-inventory/internal/stock"
)

func newTestServer(t *testing.T) (*Server, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "data.json")
	store, err := OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	ui := fstest.MapFS{"index.html": {Data: []byte("<title>ok</title>")}}
	return NewServer(store, ui), path
}

func call(t *testing.T, s http.Handler, method, url, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, url, strings.NewReader(body))
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	return rec
}

func mustOK(t *testing.T, rec *httptest.ResponseRecorder) {
	t.Helper()
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
}

func day(offset int) string {
	now := time.Now()
	return stock.AddDays(stock.NewDate(now.Year(), now.Month(), now.Day()), offset).String()
}

func TestServerReceivePickIssueFlow(t *testing.T) {
	s, path := newTestServer(t)
	mustOK(t, call(t, s, "PUT", "/api/item", `{"sku":"CURD","name":"Curd 400 g","unit":"cup"}`))

	soon := `{"sku":"CURD","lot":"A1","expiry":"` + day(2) + `","qty":6,"cost":"1,200.00"}`
	later := `{"sku":"CURD","lot":"A2","expiry":"` + day(9) + `","qty":6,"cost":"1200"}`
	rec := call(t, s, "POST", "/api/receive", later)
	mustOK(t, rec)
	var laterBatch stock.Batch
	json.Unmarshal(rec.Body.Bytes(), &laterBatch)
	mustOK(t, call(t, s, "POST", "/api/receive", soon))
	if laterBatch.CostMinor != 120000 {
		t.Fatalf("cost %d", laterBatch.CostMinor)
	}

	rec = call(t, s, "GET", "/api/pick?sku=CURD&qty=8", "")
	mustOK(t, rec)
	var plan stock.PickPlan
	json.Unmarshal(rec.Body.Bytes(), &plan)
	if len(plan.Lines) != 2 || plan.Lines[0].Lot != "A1" || plan.Lines[0].Qty != 6 || plan.Lines[1].Qty != 2 {
		t.Fatalf("plan %+v", plan)
	}

	rec = call(t, s, "POST", "/api/issue", `{"sku":"CURD","qty":1,"batchId":"`+laterBatch.ID+`"}`)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "give a reason") {
		t.Fatalf("out of order: %d %s", rec.Code, rec.Body.String())
	}
	mustOK(t, call(t, s, "POST", "/api/issue", `{"sku":"CURD","qty":3}`))

	rec = call(t, s, "GET", "/api/state", "")
	mustOK(t, rec)
	var st stateResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &st); err != nil {
		t.Fatal(err)
	}
	if len(st.Batches) != 2 || st.Batches[0].Lot != "A1" || st.Batches[0].OnHand != 3 || st.DeadStock.OnHandMinor != 60000+120000 {
		t.Fatalf("state %+v", st.Batches)
	}

	// The file on disk survives a reopen and holds the same stock.
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if info, _ := os.Stat(path); info.Mode().Perm() != 0o600 {
		t.Errorf("data file mode %v", info.Mode().Perm())
	}
	again, err := OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	again.Read(func(r *stock.Register) {
		if len(r.Batches) != 2 || len(r.Movements) != 3 {
			t.Errorf("reopened: %d batches %d moves\n%s", len(r.Batches), len(r.Movements), raw)
		}
	})
}

func TestServerRejectsBadInput(t *testing.T) {
	s, _ := newTestServer(t)
	cases := []struct{ method, url, body string }{
		{"GET", "/api/state?asOf=2026-02-30", ""},
		{"GET", "/api/pick?sku=NONE&qty=1", ""},
		{"GET", "/api/pick?sku=NONE&qty=x", ""},
		{"PUT", "/api/item", `{"sku":"A","name":"x","extra":1}`},
		{"POST", "/api/receive", `{"sku":"A","qty":1,"cost":"1.234"}`},
		{"PUT", "/api/settings", `{"dispatchMinPercent":150}`},
		{"POST", "/api/writeoff", `{"batchId":"B9999","qty":1,"reason":"x"}`},
		{"DELETE", "/api/item?sku=NONE", ""},
	}
	for _, c := range cases {
		if rec := call(t, s, c.method, c.url, c.body); rec.Code != http.StatusBadRequest {
			t.Errorf("%s %s → %d %s", c.method, c.url, rec.Code, rec.Body.String())
		}
	}
}

func TestServerRefusesCrossOriginWrites(t *testing.T) {
	s, _ := newTestServer(t)
	req := httptest.NewRequest("PUT", "/api/item", strings.NewReader(`{"sku":"A","name":"x"}`))
	req.Header.Set("Origin", "https://evil.example")
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("cross-origin write → %d", rec.Code)
	}
	req = httptest.NewRequest("PUT", "/api/item", strings.NewReader(`{"sku":"A","name":"x"}`))
	req.Header.Set("Origin", "http://"+req.Host)
	rec = httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	mustOK(t, rec)
}

func TestServerSettingsAndCSV(t *testing.T) {
	s, _ := newTestServer(t)
	rec := call(t, s, "PUT", "/api/settings", `{"business":"Kopi Corner","currency":"PHP","nearDays":5,"ladder":[{"withinDays":2,"percentOff":30}],"usageWindowDays":14,"deadStockDays":45,"dispatchMinPercent":0,"allowPastBestBefore":false}`)
	mustOK(t, rec)
	var got stock.Settings
	json.Unmarshal(rec.Body.Bytes(), &got)
	if got.Currency != "PHP" || got.NearDays != 5 || len(got.Ladder) != 1 {
		t.Fatalf("settings %+v", got)
	}
	mustOK(t, call(t, s, "PUT", "/api/item", `{"sku":"PANDESAL","name":"Pandesal","unit":"pcs"}`))
	mustOK(t, call(t, s, "POST", "/api/receive", `{"sku":"PANDESAL","expiry":"`+day(1)+`","qty":40,"cost":"120"}`))

	rec = call(t, s, "GET", "/api/actions.csv", "")
	mustOK(t, rec)
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/csv") || !strings.Contains(rec.Body.String(), "mark-down") || !strings.Contains(rec.Body.String(), ",30,") {
		t.Fatalf("actions csv %s\n%s", ct, rec.Body.String())
	}
	rec = call(t, s, "GET", "/api/batches.csv?asOf="+day(3), "")
	mustOK(t, rec)
	if !strings.Contains(rec.Body.String(), ",expired,") {
		t.Fatalf("batches csv looking ahead:\n%s", rec.Body.String())
	}
	rec = call(t, s, "GET", "/api/movements?sku=PANDESAL", "")
	mustOK(t, rec)
	if !strings.Contains(rec.Body.String(), `"kind":"receive"`) {
		t.Fatalf("movements %s", rec.Body.String())
	}
	if rec := call(t, s, "GET", "/", ""); rec.Code != http.StatusOK || rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("ui %d", rec.Code)
	}
}

func TestOpenStoreRejectsCorruptFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bad.json")
	os.WriteFile(path, []byte("{not json"), 0o600)
	if _, err := OpenStore(path); err == nil {
		t.Fatal("opened a corrupt file")
	}
	if _, err := OpenStore(filepath.Join(t.TempDir(), "missing.json")); err != nil {
		t.Fatal(err)
	}
}
