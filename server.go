package main

import (
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"strings"

	"github.com/sreenivas-sadhu-prabhakara/warranty-claim-dead-part-return/internal/reconcile"
)

const maxBodyBytes = 2 << 20 // 2 MiB; the interface never sends anything large

// Server wires the local web interface and the JSON API over one Store.
// Everything is same-origin and there is no outbound request of any kind.
type Server struct {
	store *Store
	ui    fs.FS
	mux   *http.ServeMux
}

func NewServer(store *Store, ui fs.FS) *Server {
	s := &Server{store: store, ui: ui, mux: http.NewServeMux()}
	s.routes()
	return s
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Cache-Control", "no-store")
	s.mux.ServeHTTP(w, r)
}

func (s *Server) routes() {
	s.mux.Handle("GET /", http.FileServerFS(s.ui))

	s.mux.HandleFunc("GET /api/state", s.handleState)
	s.mux.HandleFunc("GET /api/worklist", s.handleWorklist)
	s.mux.HandleFunc("GET /api/ledger", s.handleLedger)
	s.mux.HandleFunc("GET /api/verify", s.handleVerify)
	s.mux.HandleFunc("GET /api/worklist.csv", s.handleWorklistCSV)
	s.mux.HandleFunc("GET /api/ledger.csv", s.handleLedgerCSV)

	s.mux.HandleFunc("PUT /api/settings", s.handleSettings)
	s.mux.HandleFunc("POST /api/job", s.handleJob)
	s.mux.HandleFunc("POST /api/claim", s.handleClaim)
	s.mux.HandleFunc("POST /api/dispatch", s.handleDispatch)
	s.mux.HandleFunc("POST /api/ack", s.handleAck)
	s.mux.HandleFunc("POST /api/settlement", s.handleSettlement)
	s.mux.HandleFunc("POST /api/credit-note", s.handleCreditNote)
}

// ---------- reads ----------

type stateResponse struct {
	Today      reconcile.Date     `json:"today"`
	DataFile   string             `json:"dataFile"`
	Business   reconcile.Business `json:"business"`
	Params     reconcile.Params   `json:"params"`
	Defaults   reconcile.Params   `json:"defaults"`
	EntryCount int                `json:"entryCount"`
}

func (s *Server) handleState(w http.ResponseWriter, r *http.Request) {
	out := stateResponse{
		Today:    reconcile.Today(),
		DataFile: s.store.Path(),
		Defaults: reconcile.DefaultParams(),
	}
	s.store.Read(func(l *reconcile.Ledger) {
		out.Business = l.Business
		out.Params = l.Params
		out.EntryCount = len(l.Entries)
	})
	writeJSON(w, http.StatusOK, out)
}

type worklistResponse struct {
	AsOf       reconcile.Date             `json:"asOf"`
	AgeingDays int                        `json:"ageingDays"`
	Rows       []reconcile.Reconciliation `json:"rows"`
	Summary    reconcile.Summary          `json:"summary"`
}

func (s *Server) handleWorklist(w http.ResponseWriter, r *http.Request) {
	asOf, err := asOfParam(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	out := worklistResponse{AsOf: asOf, Rows: []reconcile.Reconciliation{}}
	s.store.Read(func(l *reconcile.Ledger) {
		out.AgeingDays = l.Params.AgeingDays
		rows, summary := l.Replay(asOf)
		out.Rows = append(out.Rows, rows...)
		out.Summary = summary
	})
	writeJSON(w, http.StatusOK, out)
}

type ledgerResponse struct {
	Entries []reconcile.Entry `json:"entries"`
}

func (s *Server) handleLedger(w http.ResponseWriter, r *http.Request) {
	out := ledgerResponse{Entries: []reconcile.Entry{}}
	s.store.Read(func(l *reconcile.Ledger) {
		out.Entries = append(out.Entries, l.Entries...)
	})
	writeJSON(w, http.StatusOK, out)
}

type verifyResponse struct {
	Ok       bool   `json:"ok"`
	BrokenAt int    `json:"brokenAt"`
	Reason   string `json:"reason"`
	Entries  int    `json:"entries"`
}

func (s *Server) handleVerify(w http.ResponseWriter, r *http.Request) {
	var out verifyResponse
	s.store.Read(func(l *reconcile.Ledger) {
		out.Ok, out.BrokenAt, out.Reason = l.Verify()
		out.Entries = len(l.Entries)
	})
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleWorklistCSV(w http.ResponseWriter, r *http.Request) {
	asOf, err := asOfParam(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="warranty-worklist.csv"`)
	s.store.Read(func(l *reconcile.Ledger) {
		rows, _ := l.Replay(asOf)
		_ = reconcile.WriteWorklistCSV(w, rows)
	})
}

func (s *Server) handleLedgerCSV(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="warranty-ledger.csv"`)
	s.store.Read(func(l *reconcile.Ledger) {
		_ = reconcile.WriteLedgerCSV(w, l.Entries)
	})
}

// ---------- settings ----------

type settingsRequest struct {
	Business reconcile.Business `json:"business"`
	Params   reconcile.Params   `json:"params"`
}

func (s *Server) handleSettings(w http.ResponseWriter, r *http.Request) {
	var in settingsRequest
	if err := decodeBody(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if err := s.store.SaveSettings(in.Business, in.Params); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	s.handleState(w, r)
}

// ---------- appends (one endpoint per event) ----------

type jobRequest struct {
	Supersedes     *int   `json:"supersedes"`
	JobRef         string `json:"jobRef"`
	OEM            string `json:"oem"`
	Model          string `json:"model"`
	Serial         string `json:"serial"`
	Defect         string `json:"defect"`
	RepairedOn     string `json:"repairedOn"`
	Currency       string `json:"currency"`
	TaxRegime      string `json:"taxRegime"`
	Labour         string `json:"labour"`
	Parts          string `json:"parts"`
	PartReturnable bool   `json:"partReturnable"`
	PartDesc       string `json:"partDesc"`
	Note           string `json:"note"`
}

func (s *Server) handleJob(w http.ResponseWriter, r *http.Request) {
	var in jobRequest
	if err := decodeBody(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	labour, err := money("labour", in.Labour)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	parts, err := money("parts", in.Parts)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	repaired, err := reconcile.ParseDate(in.RepairedOn)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	s.append(w, reconcile.Entry{
		Type: reconcile.JobLogged, Supersedes: in.Supersedes, JobRef: in.JobRef,
		OEM: in.OEM, Model: in.Model, Serial: in.Serial, Defect: in.Defect,
		RepairedOn: repaired, Currency: strings.TrimSpace(in.Currency), TaxRegime: in.TaxRegime,
		Labour: labour, Parts: parts, PartReturnable: in.PartReturnable, PartDesc: in.PartDesc,
		Note: in.Note,
	})
}

type claimRequest struct {
	Supersedes  *int   `json:"supersedes"`
	JobRef      string `json:"jobRef"`
	ClaimID     string `json:"claimId"`
	SubmittedOn string `json:"submittedOn"`
	Note        string `json:"note"`
}

func (s *Server) handleClaim(w http.ResponseWriter, r *http.Request) {
	var in claimRequest
	if err := decodeBody(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	submitted, err := reconcile.ParseDate(in.SubmittedOn)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if submitted.Zero() {
		writeError(w, http.StatusBadRequest, fmt.Errorf("a claim needs the date it was submitted"))
		return
	}
	s.append(w, reconcile.Entry{
		Type: reconcile.ClaimSubmitted, Supersedes: in.Supersedes, JobRef: in.JobRef,
		ClaimID: in.ClaimID, SubmittedOn: submitted, Note: in.Note,
	})
}

type partRequest struct {
	Supersedes *int   `json:"supersedes"`
	JobRef     string `json:"jobRef"`
	Ref        string `json:"ref"`
	OnDate     string `json:"onDate"`
	Note       string `json:"note"`
}

func (s *Server) handleDispatch(w http.ResponseWriter, r *http.Request) {
	s.handlePart(w, r, reconcile.PartDispatched)
}
func (s *Server) handleAck(w http.ResponseWriter, r *http.Request) {
	s.handlePart(w, r, reconcile.PartAcknowledged)
}

func (s *Server) handlePart(w http.ResponseWriter, r *http.Request, kind reconcile.EntryType) {
	var in partRequest
	if err := decodeBody(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	on, err := reconcile.ParseDate(in.OnDate)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	s.append(w, reconcile.Entry{
		Type: kind, Supersedes: in.Supersedes, JobRef: in.JobRef,
		Ref: in.Ref, OnDate: on, Note: in.Note,
	})
}

type settlementRequest struct {
	Supersedes    *int   `json:"supersedes"`
	JobRef        string `json:"jobRef"`
	Result        string `json:"result"`
	SettledAmount string `json:"settledAmount"`
	SettledOn     string `json:"settledOn"`
	OEMRef        string `json:"oemRef"`
	Note          string `json:"note"`
}

func (s *Server) handleSettlement(w http.ResponseWriter, r *http.Request) {
	var in settlementRequest
	if err := decodeBody(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	// A rejected claim pays nothing, so its amount field may be left blank.
	var amount reconcile.Money
	var err error
	if strings.TrimSpace(in.SettledAmount) != "" {
		amount, err = money("settled amount", in.SettledAmount)
		if err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
	}
	settledOn, err := reconcile.ParseDate(in.SettledOn)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	s.append(w, reconcile.Entry{
		Type: reconcile.Settlement, Supersedes: in.Supersedes, JobRef: in.JobRef,
		Result: strings.TrimSpace(in.Result), SettledAmount: amount, SettledOn: settledOn,
		OEMRef: in.OEMRef, Note: in.Note,
	})
}

type creditNoteRequest struct {
	Supersedes     *int   `json:"supersedes"`
	JobRef         string `json:"jobRef"`
	CreditNoteNo   string `json:"creditNoteNo"`
	CreditNoteDate string `json:"creditNoteDate"`
	CreditAmount   string `json:"creditAmount"`
	IsGST          bool   `json:"isGst"`
	BuyerReversed  bool   `json:"buyerReversed"`
	Note           string `json:"note"`
}

func (s *Server) handleCreditNote(w http.ResponseWriter, r *http.Request) {
	var in creditNoteRequest
	if err := decodeBody(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	amount, err := money("credit note amount", in.CreditAmount)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	date, err := reconcile.ParseDate(in.CreditNoteDate)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	s.append(w, reconcile.Entry{
		Type: reconcile.CreditNote, Supersedes: in.Supersedes, JobRef: in.JobRef,
		CreditNoteNo: in.CreditNoteNo, CreditNoteDate: date, CreditAmount: amount,
		IsGST: in.IsGST, BuyerReversed: in.BuyerReversed, Note: in.Note,
	})
}

// append stores an entry and returns it, or the validation error.
func (s *Server) append(w http.ResponseWriter, e reconcile.Entry) {
	saved, err := s.store.Append(e)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, saved)
}

// ---------- plumbing ----------

func money(field, raw string) (reconcile.Money, error) {
	v, err := reconcile.ParseMoney(raw)
	if err != nil {
		return 0, fmt.Errorf("%s: %w", field, err)
	}
	return v, nil
}

func asOfParam(r *http.Request) (reconcile.Date, error) {
	raw := r.URL.Query().Get("asOf")
	if strings.TrimSpace(raw) == "" {
		return reconcile.Today(), nil
	}
	parsed, err := reconcile.ParseDate(raw)
	if err != nil {
		return reconcile.Date{}, err
	}
	if parsed.Zero() {
		return reconcile.Today(), nil
	}
	return parsed, nil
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
	encoder := json.NewEncoder(w)
	encoder.SetEscapeHTML(true)
	_ = encoder.Encode(payload)
}

func writeError(w http.ResponseWriter, status int, err error) {
	writeJSON(w, status, map[string]string{"error": err.Error()})
}
