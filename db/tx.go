package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// TxScoped matches any sqlc-generated *Queries type implementing WithTx(*sql.Tx).
type TxScoped[Q any] interface {
	WithTx(tx *sql.Tx) Q
}

// Tx executes fn inside a database transaction on sqlDB.
// If fn returns an error or panics, the transaction is rolled back automatically
// (panics are re-raised after rollback so HTTP recovery middleware can log them).
// When fn returns nil, the transaction is committed.
func Tx(ctx context.Context, sqlDB *sql.DB, fn func(ctx context.Context, tx *sql.Tx) error, opts ...*sql.TxOptions) (err error) {
	if sqlDB == nil {
		return errors.New("db.Tx: sql.DB must not be nil")
	}
	if fn == nil {
		return errors.New("db.Tx: transaction function must not be nil")
	}
	if len(opts) > 1 {
		return errors.New("db.Tx: expected at most one *sql.TxOptions")
	}

	var txOpt *sql.TxOptions
	if len(opts) == 1 {
		txOpt = opts[0]
	}

	tx, err := sqlDB.BeginTx(ctx, txOpt)
	if err != nil {
		return fmt.Errorf("db.Tx: begin transaction: %w", err)
	}

	committed := false
	defer func() {
		if p := recover(); p != nil {
			_ = tx.Rollback()
			panic(p)
		}
		if !committed {
			_ = tx.Rollback()
		}
	}()

	if err := fn(ctx, tx); err != nil {
		return err
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("db.Tx: commit transaction: %w", err)
	}
	committed = true
	return nil
}

// WithTx begins a transaction on sqlDB, binds a sqlc-generated Queries instance
// via queries.WithTx(tx), and commits automatically when fn returns nil.
func WithTx[Q TxScoped[Q]](
	ctx context.Context,
	sqlDB *sql.DB,
	queries Q,
	fn func(ctx context.Context, q Q) error,
	opts ...*sql.TxOptions,
) error {
	if fn == nil {
		return errors.New("db.WithTx: transaction function must not be nil")
	}
	return Tx(ctx, sqlDB, func(ctx context.Context, tx *sql.Tx) error {
		return fn(ctx, queries.WithTx(tx))
	}, opts...)
}

// WithTxResult is like [WithTx] for functions that return both a typed result R
// and an error—eliminating outer temporary variables in httpx handlers.
func WithTxResult[Q TxScoped[Q], R any](
	ctx context.Context,
	sqlDB *sql.DB,
	queries Q,
	fn func(ctx context.Context, q Q) (R, error),
	opts ...*sql.TxOptions,
) (R, error) {
	var out R
	if fn == nil {
		return out, errors.New("db.WithTxResult: transaction function must not be nil")
	}
	err := Tx(ctx, sqlDB, func(ctx context.Context, tx *sql.Tx) error {
		var fnErr error
		out, fnErr = fn(ctx, queries.WithTx(tx))
		return fnErr
	}, opts...)
	if err != nil {
		var zero R
		return zero, err
	}
	return out, nil
}
