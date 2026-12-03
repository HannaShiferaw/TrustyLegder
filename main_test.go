package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func testStore(t *testing.T) *Store {
	t.Helper()
	store, err := NewStore(filepath.Join(t.TempDir(), "ledger.json"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	return store
}

func doRequest(t *testing.T, store *Store, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	var reader *strings.Reader
	if body == "" {
		reader = strings.NewReader("")
	} else {
		reader = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, path, reader)
	rec := httptest.NewRecorder()
	buildMux(store).ServeHTTP(rec, req)
	return rec
}

func TestHealth(t *testing.T) {
	rec := doRequest(t, testStore(t), http.MethodGet, "/health", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("health status = %d, want 200", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), `"ok"`) {
		t.Fatalf("health body = %s, want ok", rec.Body.String())
	}
}

func TestSeedAccounts(t *testing.T) {
	store := testStore(t)
	rec := doRequest(t, store, http.MethodGet, "/accounts", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("list status = %d", rec.Code)
	}
	var accounts []Account
	if err := json.NewDecoder(rec.Body).Decode(&accounts); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(accounts) != 6 {
		t.Fatalf("seed accounts = %d, want 6", len(accounts))
	}
	cash, ok := store.Account("1")
	if !ok || cash.Balance != 8500 {
		t.Fatalf("cash balance = %v, want 8500", cash.Balance)
	}
	bank, _ := store.Account("2")
	if bank.Balance != 78000 {
		t.Fatalf("bank balance = %v, want 78000", bank.Balance)
	}
}

func TestBalancesAreBalanced(t *testing.T) {
	rec := doRequest(t, testStore(t), http.MethodGet, "/balances", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("balances status = %d", rec.Code)
	}
	var out struct {
		TotalDebits  float64 `json:"totalDebits"`
		TotalCredits float64 `json:"totalCredits"`
		Balanced     bool    `json:"balanced"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&out); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if !out.Balanced || out.TotalDebits != 100000 || out.TotalCredits != 100000 {
		t.Fatalf("balances = debits %.0f credits %.0f balanced %v, want 100000/100000/true",
			out.TotalDebits, out.TotalCredits, out.Balanced)
	}
}

func TestCreateAccountAndValidation(t *testing.T) {
	store := testStore(t)
	rec := doRequest(t, store, http.MethodPost, "/accounts",
		`{"name":"Petty Cash","type":"asset","balance":500}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var a Account
	if err := json.NewDecoder(rec.Body).Decode(&a); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if a.ID != "7" || a.Balance != 500 {
		t.Fatalf("created account = %+v, want id 7 balance 500", a)
	}
	for _, body := range []string{
		`{"name":"","type":"asset"}`,
		`{"name":"X","type":"weird"}`,
		`{"name":"X","type":"asset","balance":-1}`,
	} {
		rec := doRequest(t, store, http.MethodPost, "/accounts", body)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("invalid account %s: status = %d, want 400", body, rec.Code)
		}
	}
}

func TestGetAccount404(t *testing.T) {
	rec := doRequest(t, testStore(t), http.MethodGet, "/accounts/999", "")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("get missing account status = %d, want 404", rec.Code)
	}
}

func TestPostTransactionMovesBalances(t *testing.T) {
	store := testStore(t)
	rec := doRequest(t, store, http.MethodPost, "/transactions",
		`{"date":"2026-12-04","description":"More supplies","debitAccountId":"6","creditAccountId":"1","amount":500}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("post status = %d, body = %s", rec.Code, rec.Body.String())
	}
	office, _ := store.Account("6")
	if office.Balance != 2000 {
		t.Fatalf("office expense = %v, want 2000", office.Balance)
	}
	cash, _ := store.Account("1")
	if cash.Balance != 8000 {
		t.Fatalf("cash = %v, want 8000", cash.Balance)
	}
	// The books must still balance after posting.
	bal := store.Balances()
	if !bal["balanced"].(bool) {
		t.Fatalf("books no longer balance after posting: %+v", bal)
	}
}

func TestPostTransactionValidation(t *testing.T) {
	store := testStore(t)
	bodies := []string{
		`{"date":"2026-12-04","description":"Same account","debitAccountId":"1","creditAccountId":"1","amount":100}`,
		`{"date":"2026-12-04","description":"Missing account","debitAccountId":"1","creditAccountId":"999","amount":100}`,
		`{"date":"2026-12-04","description":"Negative","debitAccountId":"6","creditAccountId":"1","amount":-5}`,
		`{"date":"not-a-date","description":"Bad date","debitAccountId":"6","creditAccountId":"1","amount":5}`,
		`{"date":"2026-12-04","description":"","debitAccountId":"6","creditAccountId":"1","amount":5}`,
		`{bad json`,
	}
	for _, body := range bodies {
		rec := doRequest(t, store, http.MethodPost, "/transactions", body)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("invalid transaction %s: status = %d, want 400", body, rec.Code)
		}
	}
}

func TestDeleteTransactionReverses(t *testing.T) {
	store := testStore(t)
	rec := doRequest(t, store, http.MethodPost, "/transactions",
		`{"date":"2026-12-04","description":"Temp","debitAccountId":"6","creditAccountId":"1","amount":500}`)
	var txn Transaction
	if err := json.NewDecoder(rec.Body).Decode(&txn); err != nil {
		t.Fatalf("decode: %v", err)
	}
	rec = doRequest(t, store, http.MethodDelete, "/transactions/"+txn.ID, "")
	if rec.Code != http.StatusNoContent {
		t.Fatalf("delete status = %d, want 204", rec.Code)
	}
	cash, _ := store.Account("1")
	if cash.Balance != 8500 {
		t.Fatalf("cash after reversal = %v, want 8500", cash.Balance)
	}
	rec = doRequest(t, store, http.MethodDelete, "/transactions/999", "")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("delete missing transaction status = %d, want 404", rec.Code)
	}
}

func TestDeleteAccountRules(t *testing.T) {
	store := testStore(t)
	// Account 1 has transactions, so it cannot be deleted.
	rec := doRequest(t, store, http.MethodDelete, "/accounts/1", "")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("delete account with transactions status = %d, want 400", rec.Code)
	}
	// A fresh zero-balance account can be deleted.
	rec = doRequest(t, store, http.MethodPost, "/accounts",
		`{"name":"Spare","type":"asset","balance":0}`)
	var a Account
	_ = json.NewDecoder(bytes.NewReader(rec.Body.Bytes())).Decode(&a)
	rec = doRequest(t, store, http.MethodDelete, "/accounts/"+a.ID, "")
	if rec.Code != http.StatusNoContent {
		t.Fatalf("delete fresh account status = %d, want 204", rec.Code)
	}
}

func TestTransactionsFilter(t *testing.T) {
	store := testStore(t)
	rec := doRequest(t, store, http.MethodGet, "/transactions?account=2", "")
	var txns []Transaction
	if err := json.NewDecoder(rec.Body).Decode(&txns); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(txns) != 2 {
		t.Fatalf("transactions for bank = %d, want 2", len(txns))
	}
	rec = doRequest(t, store, http.MethodGet, "/transactions?q=rent", "")
	if err := json.NewDecoder(rec.Body).Decode(&txns); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(txns) != 1 || txns[0].Description != "December rent" {
		t.Fatalf("search rent = %+v, want 1 transaction", txns)
	}
}

func TestAuditTrail(t *testing.T) {
	store := testStore(t)
	rec := doRequest(t, store, http.MethodPost, "/transactions",
		`{"date":"2026-12-04","description":"Audit check","debitAccountId":"6","creditAccountId":"1","amount":100}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("post status = %d", rec.Code)
	}
	rec = doRequest(t, store, http.MethodGet, "/audit", "")
	var entries []AuditEntry
	if err := json.NewDecoder(rec.Body).Decode(&entries); err != nil {
		t.Fatalf("decode: %v", err)
	}
	found := false
	for _, e := range entries {
		if e.Action == "transaction_posted" && strings.Contains(e.Details, "Audit check") {
			found = true
		}
	}
	if !found {
		t.Fatalf("audit trail has no transaction_posted entry: %+v", entries)
	}
}

func TestPersistenceOnReload(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ledger.json")
	store, err := NewStore(path)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	if _, err := store.CreateAccount(Account{Name: "Savings", Type: TypeAsset, Balance: 2000}); err != nil {
		t.Fatalf("CreateAccount: %v", err)
	}
	reloaded, err := NewStore(path)
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	a, ok := reloaded.Account("7")
	if !ok || a.Name != "Savings" || a.Balance != 2000 {
		t.Fatalf("reloaded account = %+v ok=%v, want Savings 2000", a, ok)
	}
	if len(reloaded.Transactions("", "", "", "")) != 3 {
		t.Fatalf("reloaded transactions = %d, want 3", len(reloaded.Transactions("", "", "", "")))
	}
}
