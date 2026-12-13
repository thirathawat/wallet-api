package postgres

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"net"
	"time"

	"github.com/jackc/pgerrcode"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jmoiron/sqlx"
	"github.com/thirathawat/wallet-api/internal/wallet"
)

// Wallets persists wallets in the user_wallet table.
type Wallets struct {
	DB *sqlx.DB
}

const selectWallets = `
	SELECT id, user_id AS userid, user_name AS username, wallet_name AS name,
	       wallet_type AS type, balance, created_at AS createdat
	FROM user_wallet`

// CheckReady checks that the deployed schema can serve wallet reads.
func (w Wallets) CheckReady(ctx context.Context) error {
	_, err := w.DB.ExecContext(ctx, selectWallets+" LIMIT 0")
	return err
}

// List returns the matching wallets or a nil slice when none match.
func (w Wallets) List(ctx context.Context, filter wallet.Filter) (wallets []wallet.Wallet, err error) {
	const query = selectWallets + `
		WHERE ($1::wallet_type IS NULL OR wallet_type = $1)
		  AND ($2::integer IS NULL OR user_id = $2)
		  AND ($3::integer IS NULL OR id > $3)
		ORDER BY id ASC
		LIMIT $4`
	kind := sql.NullString{String: filter.Type, Valid: filter.Type != ""}
	user := sql.NullString{String: filter.UserID, Valid: filter.UserID != ""}
	rows, err := w.DB.QueryContext(ctx, query, kind, user, filter.AfterID, filter.Limit)
	if err != nil {
		return nil, mapQueryError(err)
	}
	defer func() { err = errors.Join(err, rows.Close()) }()

	if err := sqlx.StructScan(rows, &wallets); err != nil {
		return nil, mapQueryError(err)
	}
	return wallets, nil
}

// Fetch returns the wallet with the given ID or wallet.ErrNotFound.
func (w Wallets) Fetch(ctx context.Context, id int) (wallet.Wallet, error) {
	const query = selectWallets + " WHERE id = $1"
	var item wallet.Wallet
	err := w.DB.GetContext(ctx, &item, query, id)
	if errors.Is(err, sql.ErrNoRows) {
		return wallet.Wallet{}, wallet.ErrNotFound
	}
	if err != nil {
		return wallet.Wallet{}, mapQueryError(err)
	}
	return item, nil
}

// Create returns the assigned ID and creation time with the submitted balance.
func (w Wallets) Create(ctx context.Context, item wallet.Wallet) (wallet.Wallet, error) {
	const query = `
		INSERT INTO user_wallet (user_id, user_name, wallet_name, wallet_type, balance, created_at)
		VALUES ($1, $2, $3, $4, $5, $6)
		RETURNING id`
	// The timestamp column stores UTC wall time at microsecond precision.
	item.CreatedAt = time.Now().UTC().Truncate(time.Microsecond)
	row := w.DB.QueryRowContext(ctx, query, item.UserID, item.UserName, item.Name, item.Type, item.Balance.String(), item.CreatedAt)
	if err := row.Scan(&item.ID); err != nil {
		return wallet.Wallet{}, mapQueryError(err)
	}
	return item, nil
}

// Update replaces all writable fields without changing the ID or creation time.
// It returns wallet.ErrNotFound if the ID does not exist.
func (w Wallets) Update(ctx context.Context, item wallet.Wallet) error {
	const query = `
		UPDATE user_wallet
		SET user_id = $1, user_name = $2, wallet_name = $3, wallet_type = $4, balance = $5
		WHERE id = $6`
	return checkAffected(w.DB.ExecContext(ctx, query, item.UserID, item.UserName, item.Name, item.Type, item.Balance.String(), item.ID))
}

// Delete removes the wallet with the given ID or returns wallet.ErrNotFound.
func (w Wallets) Delete(ctx context.Context, id int) error {
	return checkAffected(w.DB.ExecContext(ctx, "DELETE FROM user_wallet WHERE id = $1", id))
}

func checkAffected(result sql.Result, err error) error {
	if err != nil {
		return mapQueryError(err)
	}
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if count == 0 {
		return wallet.ErrNotFound
	}
	return nil
}

func mapQueryError(err error) error {
	if pgErr, ok := errors.AsType[*pgconn.PgError](err); ok {
		switch pgErr.Code {
		case pgerrcode.QueryCanceled:
			return errors.Join(wallet.ErrQueryCanceled, err)
		case pgerrcode.InvalidTextRepresentation, pgerrcode.NumericValueOutOfRange, pgerrcode.StringDataRightTruncationDataException, pgerrcode.CharacterNotInRepertoire:
			return errors.Join(wallet.ErrInvalid, err)
		case pgerrcode.LockNotAvailable, pgerrcode.TooManyConnections, pgerrcode.AdminShutdown, pgerrcode.CrashShutdown, pgerrcode.CannotConnectNow, pgerrcode.IdleSessionTimeout:
			return errors.Join(wallet.ErrUnavailable, err)
		}
		if pgerrcode.IsConnectionException(pgErr.Code) {
			return errors.Join(wallet.ErrUnavailable, err)
		}
	}
	var connectErr *pgconn.ConnectError
	var networkErr net.Error
	switch {
	case
		errors.As(err, &connectErr), errors.As(err, &networkErr),
		errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF),
		errors.Is(err, driver.ErrBadConn), errors.Is(err, pgconn.ErrConnClosed):
		return errors.Join(wallet.ErrUnavailable, err)
	}
	return err
}
