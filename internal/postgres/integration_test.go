//go:build integration

package postgres

import (
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jmoiron/sqlx"
	"github.com/thirathawat/wallet-api/internal/wallet"
)

func TestListFilters(t *testing.T) {
	db := openSeededTestDB(t)
	const script = `INSERT INTO user_wallet (id, user_id, user_name, wallet_name, wallet_type, balance)
		VALUES (0, 1, 'Jo', 'Cash', 'Savings', 5), (-9, 1, 'Jo', 'Rainy day', 'Savings', 8)`
	if _, err := db.ExecContext(t.Context(), script); err != nil {
		t.Fatalf("seeding nonpositive wallet IDs: %v", err)
	}

	store := Wallets{DB: db}
	tests := []struct {
		name   string
		filter wallet.Filter
		want   []int
	}{
		{name: "zero limit"},
		{name: "all", filter: wallet.Filter{Limit: 10}, want: []int{-9, 0, 1, 2, 3, 4, 5, 6}},
		{name: "first page", filter: wallet.Filter{Limit: 3}, want: []int{-9, 0, 1}},
		{name: "after zero", filter: wallet.Filter{AfterID: new(0), Limit: 2}, want: []int{1, 2}},
		{name: "filtered page", filter: wallet.Filter{UserID: "1", Type: "Savings", AfterID: new(-9), Limit: 3}, want: []int{0, 1}},
		{name: "after a gap", filter: wallet.Filter{Type: "Credit Card", AfterID: new(2), Limit: 1}, want: []int{5}},
		{name: "type", filter: wallet.Filter{Limit: 10, Type: "Credit Card"}, want: []int{2, 5}},
		{name: "user", filter: wallet.Filter{Limit: 10, UserID: "002"}, want: []int{4, 5, 6}},
		{name: "both", filter: wallet.Filter{Limit: 10, UserID: "1", Type: "Crypto Wallet"}, want: []int{3}},
		{name: "unknown user", filter: wallet.Filter{Limit: 10, UserID: "33"}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			items, err := store.List(t.Context(), test.filter)
			if err != nil {
				t.Fatalf("List(%+v): %v", test.filter, err)
			}
			var ids []int
			for _, item := range items {
				ids = append(ids, item.ID)
			}
			if diff := cmp.Diff(test.want, ids); diff != "" {
				t.Errorf("List(%+v) IDs (-want +got)\n%s", test.filter, diff)
			}
		})
	}
}

func TestListInvalidFilter(t *testing.T) {
	store := Wallets{DB: openTestDB(t)}
	tests := []struct {
		filter wallet.Filter
		code   string
	}{
		{filter: wallet.Filter{Limit: 10, UserID: "abc"}, code: "22P02"},
		{filter: wallet.Filter{Limit: 10, UserID: "2147483648"}, code: "22003"},
		{filter: wallet.Filter{Limit: 10, Type: "Saving"}, code: "22P02"},
		// The type parameter is bound first, so the invalid enum wins over the overflowing ID.
		{filter: wallet.Filter{Limit: 10, Type: "invalid", UserID: "2147483648"}, code: "22P02"},
	}
	for _, test := range tests {
		_, err := store.List(t.Context(), test.filter)
		if !errors.Is(err, wallet.ErrInvalid) || !hasSQLState(err, test.code) {
			t.Errorf("List(%+v) error = %v, want ErrInvalid with SQLSTATE %s", test.filter, err, test.code)
		}
	}
}

func TestCreationTimeDefault(t *testing.T) {
	db := openTestDB(t)
	ctx := t.Context()
	if _, err := db.ExecContext(ctx, "SET TIME ZONE 'Asia/Bangkok'"); err != nil {
		t.Fatalf("setting the session time zone: %v", err)
	}

	const query = `
		INSERT INTO user_wallet (user_id, user_name, wallet_name, wallet_type, balance)
		VALUES (1, 'Jo', 'Daily', 'Savings', 1)
		RETURNING created_at = (CURRENT_TIMESTAMP AT TIME ZONE 'UTC')`
	var utc bool
	if err := db.QueryRowContext(ctx, query).Scan(&utc); err != nil {
		t.Fatalf("inserting a wallet without created_at: %v", err)
	}
	if !utc {
		t.Error("inserting a wallet in Asia/Bangkok defaulted created_at to a non-UTC time")
	}
	if _, err := db.ExecContext(ctx, "UPDATE user_wallet SET created_at = NULL"); !hasSQLState(err, "23502") {
		t.Errorf("setting created_at to NULL returned %v, want SQLSTATE 23502", err)
	}
}

func TestListNullTimestamp(t *testing.T) {
	db := openSeededTestDB(t)
	const script = `
		ALTER TABLE user_wallet RENAME TO wallets;
		CREATE TEMP VIEW user_wallet AS
		    SELECT id, user_id, user_name, wallet_name, wallet_type, balance,
		           CASE WHEN id <> 2 THEN created_at END AS created_at
		    FROM wallets;`
	if _, err := db.ExecContext(t.Context(), script); err != nil {
		t.Fatalf("setting up a null timestamp in the read projection: %v", err)
	}

	store := Wallets{DB: db}
	items, err := store.List(t.Context(), wallet.Filter{Limit: 10})
	if len(items) != 0 || err == nil || errors.Is(err, wallet.ErrInvalid) || errors.Is(err, wallet.ErrNotFound) {
		t.Errorf("List with limit 10 and NULL creation time = (%v, %v), want no rows and a scan error", items, err)
	}
}

func TestListLateError(t *testing.T) {
	db := openSeededTestDB(t)
	// Return a valid row before a server error to exercise iteration failure.
	const script = `
		ALTER TABLE user_wallet RENAME TO wallets;
		CREATE TEMP VIEW user_wallet AS
		    SELECT * FROM wallets WHERE id = 1
		    UNION ALL
		    SELECT id, user_id, user_name, wallet_name, wallet_type, balance / (id - 2), created_at
		    FROM wallets WHERE id = 2;`
	if _, err := db.ExecContext(t.Context(), script); err != nil {
		t.Fatalf("setting up failing view: %v", err)
	}

	store := Wallets{DB: db}
	items, err := store.List(t.Context(), wallet.Filter{Limit: 10})
	if len(items) != 0 || !hasSQLState(err, "22012") || errors.Is(err, wallet.ErrInvalid) {
		t.Errorf("List with limit 10 after a database error = (%v, %v), want no rows and division by zero", items, err)
	}
}

func TestListErrorWhileClosing(t *testing.T) {
	db := openSeededTestDB(t)
	// Use the primary key index to stream rows in order. The NULL timestamp
	// fails the first scan, then closing the rows reads the division error.
	const script = `
		SET enable_seqscan = off;
		ALTER TABLE user_wallet RENAME TO wallets;
		CREATE TEMP VIEW user_wallet AS
		    SELECT id, user_id, user_name, wallet_name, wallet_type,
		           balance / (id - 2) AS balance, NULL::timestamp AS created_at
		    FROM wallets;`
	if _, err := db.ExecContext(t.Context(), script); err != nil {
		t.Fatalf("setting up failing view: %v", err)
	}

	store := Wallets{DB: db}
	items, err := store.List(t.Context(), wallet.Filter{Limit: 2})
	if len(items) != 0 {
		t.Errorf("List with limit 2 after a scan error returned %d rows, want none", len(items))
	}
	type joinedError interface {
		error
		Unwrap() []error
	}
	joined, ok := errors.AsType[joinedError](err)
	if !ok {
		t.Fatalf("List with limit 2 returned %v, want both scan and close errors", err)
	}
	causes := joined.Unwrap()
	if len(causes) != 2 || !hasSQLState(causes[1], "22012") {
		t.Errorf("List with limit 2 returned %v, want scan error followed by division by zero", causes)
	}
}

func TestWalletLifecycle(t *testing.T) {
	ctx := t.Context()
	db := openSeededTestDB(t)
	if _, err := db.ExecContext(ctx, "SET TIME ZONE 'Asia/Bangkok'"); err != nil {
		t.Fatalf("setting session time zone: %v", err)
	}
	store := Wallets{DB: db}
	input := wallet.Wallet{
		ID:       1,
		UserID:   33,
		UserName: "Somchai สวัสดี",
		Name:     "My wallet's name",
		Type:     "Savings",
		// This rounds to 9.33 if converted to float64 before reaching PostgreSQL.
		Balance:   "9.324999999999999999",
		CreatedAt: time.Unix(1, 0),
	}
	start := time.Now().Truncate(time.Microsecond)
	created, err := store.Create(ctx, input)
	if err != nil {
		t.Fatalf("Create(%+v): %v", input, err)
	}
	if created.CreatedAt.Before(start) || created.CreatedAt.After(time.Now()) || created.CreatedAt.Location() != time.UTC {
		t.Errorf("Create(%+v) created_at = %v, want the current UTC time", input, created.CreatedAt)
	}
	const wantID = 7
	want := input
	want.ID = wantID
	want.CreatedAt = created.CreatedAt
	if diff := cmp.Diff(want, created); diff != "" {
		t.Errorf("Create(%+v) (-want +got)\n%s", input, diff)
	}

	saved, err := store.Fetch(ctx, wantID)
	if err != nil {
		t.Fatalf("Fetch(%d) after Create: %v", wantID, err)
	}
	want.Balance = "9.32"
	if diff := cmp.Diff(want, saved); diff != "" {
		t.Errorf("Fetch(%d) after Create (-want +got)\n%s", wantID, diff)
	}

	replacement := wallet.Wallet{
		ID:        wantID,
		UserID:    98,
		UserName:  "Jane",
		Name:      "Travel",
		Type:      "Credit Card",
		Balance:   "-39.725",
		CreatedAt: time.Unix(2, 0),
	}
	if err := store.Update(ctx, replacement); err != nil {
		t.Fatalf("Update(%+v): %v", replacement, err)
	}
	filter := wallet.Filter{Limit: 10, UserID: "98", Type: "Credit Card"}
	items, err := store.List(ctx, filter)
	if err != nil {
		t.Fatalf("List(%+v) after Update: %v", filter, err)
	}
	want = replacement
	want.CreatedAt = created.CreatedAt
	want.Balance = "-39.73"
	if diff := cmp.Diff([]wallet.Wallet{want}, items); diff != "" {
		t.Errorf("List(%+v) after Update (-want +got)\n%s", filter, diff)
	}

	if err := store.Delete(ctx, wantID); err != nil {
		t.Fatalf("Delete(%d): %v", wantID, err)
	}
	if _, err := store.Fetch(ctx, wantID); !errors.Is(err, wallet.ErrNotFound) {
		t.Errorf("Fetch(%d) after Delete returned %v, want ErrNotFound", wantID, err)
	}
	if err := store.Update(ctx, replacement); !errors.Is(err, wallet.ErrNotFound) {
		t.Errorf("Update(%+v) after Delete returned %v, want ErrNotFound", replacement, err)
	}
	if err := store.Delete(ctx, wantID); !errors.Is(err, wallet.ErrNotFound) {
		t.Errorf("Delete(%d) after Delete returned %v, want ErrNotFound", wantID, err)
	}
	items, err = store.List(ctx, filter)
	if err != nil || len(items) != 0 {
		t.Errorf("List(%+v) after Delete = (%v, %v), want no items and no error", filter, items, err)
	}
	items, err = store.List(ctx, wallet.Filter{Limit: 10})
	if err != nil || len(items) != 6 {
		t.Errorf("List unfiltered with limit 10 after Delete = (%v, %v), want six seed wallets and no error", items, err)
	}
}

func TestWalletWriteInvalidInput(t *testing.T) {
	store := Wallets{DB: openSeededTestDB(t)}
	tests := []struct {
		name string
		item wallet.Wallet
		code string
	}{
		{name: "overflow", item: wallet.Wallet{ID: 1, Type: "Savings", Balance: "99999999.995"}, code: "22003"},
		{name: "name", item: wallet.Wallet{ID: 1, Type: "Savings", Balance: "1", Name: strings.Repeat("x", 256)}, code: "22001"},
		{name: "null byte", item: wallet.Wallet{ID: 1, Type: "Savings", Balance: "1", UserName: "a\x00b"}, code: "22021"},
		{name: "type", item: wallet.Wallet{ID: 1, Type: "Saving", Balance: "1"}, code: "22P02"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := store.Create(t.Context(), test.item)
			if !errors.Is(err, wallet.ErrInvalid) || !hasSQLState(err, test.code) {
				t.Errorf("Create(%+v) error = %v, want ErrInvalid with SQLSTATE %s", test.item, err, test.code)
			}
			err = store.Update(t.Context(), test.item)
			if !errors.Is(err, wallet.ErrInvalid) || !hasSQLState(err, test.code) {
				t.Errorf("Update(%+v) error = %v, want ErrInvalid with SQLSTATE %s", test.item, err, test.code)
			}
		})
	}
}

func TestWalletDatabaseFailure(t *testing.T) {
	db := openTestDB(t)
	if _, err := db.ExecContext(t.Context(), "DROP TABLE pg_temp.user_wallet"); err != nil {
		t.Fatalf("dropping temporary table: %v", err)
	}
	store := Wallets{DB: db}
	_, err := store.Fetch(t.Context(), 1)
	if !hasSQLState(err, "42P01") || errors.Is(err, wallet.ErrNotFound) || errors.Is(err, wallet.ErrInvalid) {
		t.Errorf("Fetch(1) without a table returned %v, want the database error", err)
	}
}

func TestSchemaStartsEmpty(t *testing.T) {
	db := openTestDB(t)
	var count int
	if err := db.QueryRowContext(t.Context(), "SELECT count(*) FROM user_wallet").Scan(&count); err != nil {
		t.Fatalf("reading wallet count after schema creation: %v", err)
	}
	if count != 0 {
		t.Errorf("wallet count after schema creation = %d, want 0", count)
	}
}

func TestCheckReady(t *testing.T) {
	db := openTestDB(t)
	store := Wallets{DB: db}
	if err := store.CheckReady(t.Context()); err != nil {
		t.Errorf("CheckReady on an empty wallet table: %v", err)
	}
	if _, err := db.ExecContext(t.Context(), "ALTER TABLE user_wallet RENAME TO missing_wallets"); err != nil {
		t.Fatalf("hiding the wallet table: %v", err)
	}
	if err := store.CheckReady(t.Context()); err == nil {
		t.Error("CheckReady without the wallet table succeeded, want error")
	}
}

func openSeededTestDB(t *testing.T) *sqlx.DB {
	t.Helper()
	db := openTestDB(t)
	loadSQL(t, db, "../../init.sql")
	return db
}

func openTestDB(t *testing.T) *sqlx.DB {
	t.Helper()
	cfg, err := readConfig("")
	if err != nil {
		t.Fatalf("reading test database settings: %v", err)
	}

	// Each connection resolves the schema and seed only in its own temporary namespace.
	cfg.RuntimeParams["search_path"] = "pg_temp"
	db := openPool(cfg)
	db.SetMaxOpenConns(1)
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Errorf("closing test database: %v", err)
		}
	})

	loadSQL(t, db, "../../migrations/001_wallets.sql")
	return db
}

func loadSQL(t *testing.T, db *sqlx.DB, path string) {
	t.Helper()
	script, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading %s: %v", path, err)
	}
	if _, err := db.ExecContext(t.Context(), string(script)); err != nil {
		t.Fatalf("executing %s: %v", path, err)
	}
}

func hasSQLState(err error, code string) bool {
	pgErr, ok := errors.AsType[*pgconn.PgError](err)
	return ok && pgErr.SQLState() == code
}
