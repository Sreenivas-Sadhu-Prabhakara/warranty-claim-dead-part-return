package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"testing/fstest"

	"github.com/sreenivas-sadhu-prabhakara/warranty-claim-dead-part-return/internal/reconcile"
)

func newTestServer(t *testing.T) *httptest.Server {
	t.Helper()
	store, err := OpenStore(filepath.Join(t.TempDir(), "data.json"))
	if err != nil {
		t.Fatal(err)
	}
	ui := fstest.MapFS{"index.html": {Data: []byte("<!doctype html><title>t</title>")}}
	return httptest.NewServer(NewServer(store, ui))
}

func post(t *testing.T, srv *httptest.Server, path string, body any) (int, map[string]any) {
	t.Helper()
	raw, _ := json.Marshal(body)
	resp, err := http.Post(srv.URL+path, "application/json", bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	var out map[string]any
	_ = json.Unmarshal(data, &out)
	return resp.StatusCode, out
}

func getJSON(t *testing.T, srv *httptest.Server, path string, into any) {
	t.Helper()
	resp, err := http.Get(srv.URL + path)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("GET %s = %d", path, resp.StatusCode)
	}
	data, _ := io.ReadAll(resp.Body)
	if err := json.Unmarshal(data, into); err != nil {
		t.Fatalf("decode %s: %v", path, err)
	}
}

// A job posted with a grouped money string (as the form sends it) must land as
// the exact minor-unit amount and reconcile.
func TestAPIJobAndReconcile(t *testing.T) {
	srv := newTestServer(t)
	defer srv.Close()

	code, _ := post(t, srv, "/api/job", map[string]any{
		"jobRef": "WJ-1", "oem": "Acme", "model": "AC-1", "currency": "INR",
		"taxRegime": "IN-GST", "labour": "1,200.00", "parts": "300.50",
		"repairedOn": "2026-05-10", "partReturnable": true,
	})
	if code != 200 {
		t.Fatalf("job POST = %d", code)
	}
	post(t, srv, "/api/settlement", map[string]any{
		"jobRef": "WJ-1", "result": "short", "settledAmount": "1,000.00", "settledOn": "2026-07-01",
	})

	var wl worklistResponse
	getJSON(t, srv, "/api/worklist?asOf=2026-07-10", &wl)
	if len(wl.Rows) != 1 {
		t.Fatalf("want 1 row, got %d", len(wl.Rows))
	}
	r := wl.Rows[0]
	if r.Claimed != 150050 { // 1200.00 + 300.50
		t.Errorf("claimed = %d, want 150050", r.Claimed)
	}
	if r.Status != reconcile.StatusShortPaid || r.Shortfall != 50050 {
		t.Errorf("status %q shortfall %d, want short-paid / 50050", r.Status, r.Shortfall)
	}
}

// A malformed money string is refused at the boundary with a clear error.
func TestAPIRejectsBadMoney(t *testing.T) {
	srv := newTestServer(t)
	defer srv.Close()
	code, out := post(t, srv, "/api/job", map[string]any{
		"jobRef": "WJ-2", "oem": "Acme", "currency": "INR", "taxRegime": "IN-GST",
		"labour": "1,5", "parts": "0", "repairedOn": "2026-05-10",
	})
	if code != 400 {
		t.Fatalf("a bad money string should be a 400, got %d", code)
	}
	if out["error"] == nil {
		t.Error("the refusal should carry an error message")
	}
}

// The verify endpoint reports a clean chain.
func TestAPIVerify(t *testing.T) {
	srv := newTestServer(t)
	defer srv.Close()
	post(t, srv, "/api/job", map[string]any{
		"jobRef": "WJ-3", "oem": "Acme", "currency": "INR", "taxRegime": "IN-GST",
		"labour": "500", "parts": "0", "repairedOn": "2026-05-10",
	})
	var v verifyResponse
	getJSON(t, srv, "/api/verify", &v)
	if !v.Ok || v.Entries != 1 {
		t.Errorf("verify = %+v, want ok with 1 entry", v)
	}
}

// Unknown JSON fields are rejected, so a typo in the client does not get saved
// as silent nonsense.
func TestAPIRejectsUnknownField(t *testing.T) {
	srv := newTestServer(t)
	defer srv.Close()
	code, _ := post(t, srv, "/api/job", map[string]any{
		"jobRef": "WJ-4", "currency": "INR", "taxRegime": "IN-GST", "labour": "1",
		"repairedOn": "2026-05-10", "surprise": "value",
	})
	if code != 400 {
		t.Errorf("an unknown field should be refused, got %d", code)
	}
}
