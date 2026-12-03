package main

import (
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
)

var errNotFound = errors.New("not found")

func main() {
	port := os.Getenv("PORT")
	if port == "" {
		port = "9022"
	}
	dataFile := os.Getenv("LEDGER_FILE")
	if dataFile == "" {
		dataFile = "ledger.json"
	}
	ensureDir(dataFile)

	store, err := NewStore(dataFile)
	if err != nil {
		log.Fatalf("cannot open ledger: %v", err)
	}

	server := &http.Server{
		Addr:         ":" + port,
		Handler:      buildMux(store),
		ReadTimeout:  10 * time.Second,
		WriteTimeout: 10 * time.Second,
	}
	log.Printf("trustylegder listening on port %s", port)
	log.Fatal(server.ListenAndServe())
}

// buildMux wires every route to the store. Tests use this same
// function, so the tests run the real server routes.
func buildMux(store *Store) *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("/health", healthHandler)
	mux.HandleFunc("/accounts", func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			writeJSON(w, http.StatusOK, store.Accounts())
		case http.MethodPost:
			var a Account
			if err := json.NewDecoder(r.Body).Decode(&a); err != nil {
				writeError(w, http.StatusBadRequest, "bad json")
				return
			}
			saved, err := store.CreateAccount(a)
			if err != nil {
				writeError(w, http.StatusBadRequest, err.Error())
				return
			}
			writeJSON(w, http.StatusCreated, saved)
		default:
			writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		}
	})
	mux.HandleFunc("/accounts/", func(w http.ResponseWriter, r *http.Request) {
		id := strings.TrimPrefix(r.URL.Path, "/accounts/")
		if id == "" || strings.Contains(id, "/") {
			writeError(w, http.StatusNotFound, "account not found")
			return
		}
		switch r.Method {
		case http.MethodGet:
			a, ok := store.Account(id)
			if !ok {
				writeError(w, http.StatusNotFound, "account not found")
				return
			}
			writeJSON(w, http.StatusOK, a)
		case http.MethodPut:
			var body struct {
				Name string `json:"name"`
				Type string `json:"type"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				writeError(w, http.StatusBadRequest, "bad json")
				return
			}
			updated, err := store.UpdateAccount(id, body.Name, body.Type)
			if err != nil {
				if errors.Is(err, errNotFound) {
					writeError(w, http.StatusNotFound, "account not found")
					return
				}
				writeError(w, http.StatusBadRequest, err.Error())
				return
			}
			writeJSON(w, http.StatusOK, updated)
		case http.MethodDelete:
			if err := store.DeleteAccount(id); err != nil {
				if errors.Is(err, errNotFound) {
					writeError(w, http.StatusNotFound, "account not found")
					return
				}
				writeError(w, http.StatusBadRequest, err.Error())
				return
			}
			w.WriteHeader(http.StatusNoContent)
		default:
			writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		}
	})
	mux.HandleFunc("/balances", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		writeJSON(w, http.StatusOK, store.Balances())
	})
	mux.HandleFunc("/transactions", func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			q := r.URL.Query()
			writeJSON(w, http.StatusOK, store.Transactions(
				strings.TrimSpace(q.Get("account")),
				strings.TrimSpace(q.Get("q")),
				strings.TrimSpace(q.Get("from")),
				strings.TrimSpace(q.Get("to")),
			))
		case http.MethodPost:
			var t Transaction
			if err := json.NewDecoder(r.Body).Decode(&t); err != nil {
				writeError(w, http.StatusBadRequest, "bad json")
				return
			}
			saved, err := store.PostTransaction(t)
			if err != nil {
				writeError(w, http.StatusBadRequest, err.Error())
				return
			}
			writeJSON(w, http.StatusCreated, saved)
		default:
			writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		}
	})
	mux.HandleFunc("/transactions/", func(w http.ResponseWriter, r *http.Request) {
		id := strings.TrimPrefix(r.URL.Path, "/transactions/")
		if id == "" || strings.Contains(id, "/") {
			writeError(w, http.StatusNotFound, "transaction not found")
			return
		}
		switch r.Method {
		case http.MethodGet:
			t, ok := store.Transaction(id)
			if !ok {
				writeError(w, http.StatusNotFound, "transaction not found")
				return
			}
			writeJSON(w, http.StatusOK, t)
		case http.MethodDelete:
			if err := store.DeleteTransaction(id); err != nil {
				writeError(w, http.StatusNotFound, "transaction not found")
				return
			}
			w.WriteHeader(http.StatusNoContent)
		default:
			writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		}
	})
	mux.HandleFunc("/audit", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		limit := 0
		if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
			n, err := strconv.Atoi(raw)
			if err != nil || n < 0 {
				writeError(w, http.StatusBadRequest, "limit must be a whole number")
				return
			}
			limit = n
		}
		entries := store.Audit()
		if limit > 0 && limit < len(entries) {
			entries = entries[len(entries)-limit:]
		}
		writeJSON(w, http.StatusOK, entries)
	})
	return mux
}

func healthHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}
