package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Account types. Each type has a normal balance side: assets and
// expenses normally carry a debit balance, liabilities, equity and
// income normally carry a credit balance.
const (
	TypeAsset     = "asset"
	TypeLiability = "liability"
	TypeEquity    = "equity"
	TypeIncome    = "income"
	TypeExpense   = "expense"
)

var accountTypes = map[string]bool{
	TypeAsset: true, TypeLiability: true, TypeEquity: true,
	TypeIncome: true, TypeExpense: true,
}

// Account is one place money sits: cash, the bank, rent, salary, and so on.
type Account struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Type      string    `json:"type"`
	Balance   float64   `json:"balance"`
	CreatedAt time.Time `json:"createdAt"`
}

// Transaction is one double-entry move: money leaves one account
// (the credit side) and arrives in another (the debit side).
// The amount is always the same on both sides, so the books balance.
type Transaction struct {
	ID              string    `json:"id"`
	Date            string    `json:"date"`
	Description     string    `json:"description"`
	DebitAccountID  string    `json:"debitAccountId"`
	CreditAccountID string    `json:"creditAccountId"`
	Amount          float64   `json:"amount"`
	CreatedAt       time.Time `json:"createdAt"`
}

// AuditEntry is one line in the audit trail: what happened, when, and to what.
type AuditEntry struct {
	ID      string    `json:"id"`
	Time    time.Time `json:"time"`
	Action  string    `json:"action"`
	Details string    `json:"details"`
}

type ledgerData struct {
	Accounts     []Account     `json:"accounts"`
	Transactions []Transaction `json:"transactions"`
	Audit        []AuditEntry  `json:"audit"`
	NextAccount  int           `json:"nextAccount"`
	NextTxn      int           `json:"nextTransaction"`
	NextAudit    int           `json:"nextAudit"`
}

// Store keeps the whole ledger in memory and saves it to a JSON file
// after every change, so nothing is lost on a restart.
type Store struct {
	mu   sync.Mutex
	path string
	data ledgerData
}

func NewStore(path string) (*Store, error) {
	s := &Store{path: path}
	raw, err := os.ReadFile(path)
	if err != nil {
		if !os.IsNotExist(err) {
			return nil, err
		}
		s.seed()
		return s, s.saveLocked()
	}
	if len(strings.TrimSpace(string(raw))) == 0 {
		s.seed()
		return s, s.saveLocked()
	}
	if err := json.Unmarshal(raw, &s.data); err != nil {
		return nil, fmt.Errorf("cannot read ledger file: %w", err)
	}
	if s.data.Accounts == nil {
		s.data.Accounts = []Account{}
	}
	if s.data.Transactions == nil {
		s.data.Transactions = []Transaction{}
	}
	if s.data.Audit == nil {
		s.data.Audit = []AuditEntry{}
	}
	return s, nil
}

// seed fills a brand-new ledger with a few accounts and transactions
// that already balance: cash and bank on one side, owner equity on
// the other, then a salary in and rent out.
func (s *Store) seed() {
	now := time.Now().UTC()
	s.data = ledgerData{
		Accounts: []Account{
			{ID: "1", Name: "Cash", Type: TypeAsset, Balance: 10000, CreatedAt: now},
			{ID: "2", Name: "Bank", Type: TypeAsset, Balance: 45000, CreatedAt: now},
			{ID: "3", Name: "Owner Equity", Type: TypeEquity, Balance: 55000, CreatedAt: now},
			{ID: "4", Name: "Salary Income", Type: TypeIncome, Balance: 0, CreatedAt: now},
			{ID: "5", Name: "Rent Expense", Type: TypeExpense, Balance: 0, CreatedAt: now},
			{ID: "6", Name: "Office Expense", Type: TypeExpense, Balance: 0, CreatedAt: now},
		},
		NextAccount: 7,
		NextTxn:     1,
		NextAudit:   1,
	}
	s.postSeedLocked(Transaction{Date: "2026-12-01", Description: "December salary", DebitAccountID: "2", CreditAccountID: "4", Amount: 45000})
	s.postSeedLocked(Transaction{Date: "2026-12-02", Description: "December rent", DebitAccountID: "5", CreditAccountID: "2", Amount: 12000})
	s.postSeedLocked(Transaction{Date: "2026-12-03", Description: "Office supplies, paid in cash", DebitAccountID: "6", CreditAccountID: "1", Amount: 1500})
	s.addAuditLocked("ledger_created", "ledger started with 6 accounts and 3 transactions")
}

// postSeedLocked posts a transaction while seeding, without validation
// or saving (the caller saves once at the end).
func (s *Store) postSeedLocked(t Transaction) {
	t.ID = strconv.Itoa(s.data.NextTxn)
	s.data.NextTxn++
	t.CreatedAt = time.Now().UTC()
	s.applyLocked(t)
	s.data.Transactions = append(s.data.Transactions, t)
}

// applyLocked moves the money. A debit raises asset and expense
// accounts and lowers the rest; a credit does the opposite.
func (s *Store) applyLocked(t Transaction) {
	for i := range s.data.Accounts {
		a := &s.data.Accounts[i]
		if a.ID == t.DebitAccountID {
			if a.Type == TypeAsset || a.Type == TypeExpense {
				a.Balance += t.Amount
			} else {
				a.Balance -= t.Amount
			}
		}
		if a.ID == t.CreditAccountID {
			if a.Type == TypeAsset || a.Type == TypeExpense {
				a.Balance -= t.Amount
			} else {
				a.Balance += t.Amount
			}
		}
	}
}

func (s *Store) saveLocked() error {
	raw, err := json.MarshalIndent(s.data, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0644); err != nil {
		return err
	}
	if err := os.Rename(tmp, s.path); err != nil {
		return err
	}
	return nil
}

func (s *Store) addAuditLocked(action, details string) {
	s.data.Audit = append(s.data.Audit, AuditEntry{
		ID:      strconv.Itoa(s.data.NextAudit),
		Time:    time.Now().UTC(),
		Action:  action,
		Details: details,
	})
	s.data.NextAudit++
}

func (s *Store) findAccount(id string) *Account {
	for i := range s.data.Accounts {
		if s.data.Accounts[i].ID == id {
			return &s.data.Accounts[i]
		}
	}
	return nil
}

func (s *Store) Accounts() []Account {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Account, len(s.data.Accounts))
	copy(out, s.data.Accounts)
	return out
}

func (s *Store) Account(id string) (Account, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	a := s.findAccount(id)
	if a == nil {
		return Account{}, false
	}
	return *a, true
}

func (s *Store) CreateAccount(a Account) (Account, error) {
	a.Name = strings.TrimSpace(a.Name)
	a.Type = strings.ToLower(strings.TrimSpace(a.Type))
	if a.Name == "" {
		return Account{}, errors.New("account name is required")
	}
	if !accountTypes[a.Type] {
		return Account{}, errors.New("account type must be asset, liability, equity, income or expense")
	}
	if a.Balance < 0 {
		return Account{}, errors.New("opening balance cannot be negative")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	a.ID = strconv.Itoa(s.data.NextAccount)
	s.data.NextAccount++
	a.CreatedAt = time.Now().UTC()
	s.data.Accounts = append(s.data.Accounts, a)
	s.addAuditLocked("account_created", fmt.Sprintf("account %s (%s) created", a.Name, a.Type))
	return a, s.saveLocked()
}

func (s *Store) UpdateAccount(id string, name, accType string) (Account, error) {
	name = strings.TrimSpace(name)
	accType = strings.ToLower(strings.TrimSpace(accType))
	if name == "" {
		return Account{}, errors.New("account name is required")
	}
	if !accountTypes[accType] {
		return Account{}, errors.New("account type must be asset, liability, equity, income or expense")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	a := s.findAccount(id)
	if a == nil {
		return Account{}, errNotFound
	}
	a.Name = name
	a.Type = accType
	s.addAuditLocked("account_updated", fmt.Sprintf("account %s renamed to %s (%s)", id, name, accType))
	if err := s.saveLocked(); err != nil {
		return Account{}, err
	}
	return *a, nil
}

func (s *Store) DeleteAccount(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, t := range s.data.Transactions {
		if t.DebitAccountID == id || t.CreditAccountID == id {
			return errors.New("cannot delete an account that has transactions")
		}
	}
	for i, a := range s.data.Accounts {
		if a.ID == id {
			if a.Balance != 0 {
				return errors.New("cannot delete an account with a non-zero balance")
			}
			s.data.Accounts = append(s.data.Accounts[:i], s.data.Accounts[i+1:]...)
			s.addAuditLocked("account_deleted", fmt.Sprintf("account %s (%s) deleted", a.Name, id))
			return s.saveLocked()
		}
	}
	return errNotFound
}

// Balances returns every account with its balance, plus a check that
// the books still balance: total debits must equal total credits.
func (s *Store) Balances() map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	accounts := make([]Account, len(s.data.Accounts))
	copy(accounts, s.data.Accounts)
	var debits, credits float64
	for _, a := range accounts {
		if a.Type == TypeAsset || a.Type == TypeExpense {
			debits += a.Balance
		} else {
			credits += a.Balance
		}
	}
	return map[string]any{
		"accounts":      accounts,
		"totalDebits":   debits,
		"totalCredits":  credits,
		"balanced":      debits == credits,
		"totalAccounts": len(accounts),
	}
}

func (s *Store) Transactions(accountID, q, from, to string) []Transaction {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []Transaction{}
	for _, t := range s.data.Transactions {
		if accountID != "" && t.DebitAccountID != accountID && t.CreditAccountID != accountID {
			continue
		}
		if q != "" && !strings.Contains(strings.ToLower(t.Description), strings.ToLower(q)) {
			continue
		}
		if from != "" && t.Date < from {
			continue
		}
		if to != "" && t.Date > to {
			continue
		}
		out = append(out, t)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Date == out[j].Date {
			return out[i].ID < out[j].ID
		}
		return out[i].Date < out[j].Date
	})
	return out
}

func (s *Store) Transaction(id string) (Transaction, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, t := range s.data.Transactions {
		if t.ID == id {
			return t, true
		}
	}
	return Transaction{}, false
}

func (s *Store) PostTransaction(t Transaction) (Transaction, error) {
	t.Description = strings.TrimSpace(t.Description)
	t.Date = strings.TrimSpace(t.Date)
	if t.Description == "" {
		return Transaction{}, errors.New("description is required")
	}
	if _, err := time.Parse("2006-01-02", t.Date); err != nil {
		return Transaction{}, errors.New("date must look like 2026-12-03")
	}
	if t.Amount <= 0 {
		return Transaction{}, errors.New("amount must be positive")
	}
	if t.DebitAccountID == t.CreditAccountID {
		return Transaction{}, errors.New("debit and credit accounts must be different")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.findAccount(t.DebitAccountID) == nil {
		return Transaction{}, errors.New("debit account does not exist")
	}
	if s.findAccount(t.CreditAccountID) == nil {
		return Transaction{}, errors.New("credit account does not exist")
	}
	t.ID = strconv.Itoa(s.data.NextTxn)
	s.data.NextTxn++
	t.CreatedAt = time.Now().UTC()
	s.applyLocked(t)
	s.data.Transactions = append(s.data.Transactions, t)
	s.addAuditLocked("transaction_posted", fmt.Sprintf("transaction %s: %.2f from account %s to account %s (%s)", t.ID, t.Amount, t.CreditAccountID, t.DebitAccountID, t.Description))
	return t, s.saveLocked()
}

// DeleteTransaction removes a transaction and reverses its money
// movement, so the balances go back to how they were.
func (s *Store) DeleteTransaction(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, t := range s.data.Transactions {
		if t.ID == id {
			reverse := Transaction{
				DebitAccountID:  t.CreditAccountID,
				CreditAccountID: t.DebitAccountID,
				Amount:          t.Amount,
			}
			s.applyLocked(reverse)
			s.data.Transactions = append(s.data.Transactions[:i], s.data.Transactions[i+1:]...)
			s.addAuditLocked("transaction_deleted", fmt.Sprintf("transaction %s deleted and reversed (%s)", id, t.Description))
			return s.saveLocked()
		}
	}
	return errNotFound
}

func (s *Store) Audit() []AuditEntry {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]AuditEntry, len(s.data.Audit))
	copy(out, s.data.Audit)
	return out
}

// ensure the data dir exists for a ledger file in a subfolder.
func ensureDir(path string) {
	dir := filepath.Dir(path)
	if dir != "." && dir != "" {
		_ = os.MkdirAll(dir, 0755)
	}
}
