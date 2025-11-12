package repository

import (
	"context"
	"database/sql"
	"fmt"
	"log"
	"log/slog"
	"time"

	"github.com/abahernest/mobility-asset-financing/domain"
)

// QueryExecutor is an interface that both *sql.DB and *sql.Tx implement
// This allows us to write functions that work with both types interchangeably
type QueryExecutor interface {
	QueryRowContext(ctx context.Context, query string, args ...interface{}) *sql.Row
	ExecContext(ctx context.Context, query string, args ...interface{}) (sql.Result, error)
}

type postgresRepository struct {
	conn *sql.DB
}

type IPostgresRepository interface {
	CommitTx(tx *sql.Tx) error
	BeginTx(ctx context.Context, existingTx ...*sql.Tx) (*sql.Tx, error)
	RollbackTx(tx *sql.Tx) error
	GetPaymentRecord(ctx context.Context, tx QueryExecutor, txRef string) (*domain.IPayment, error)
	InsertPaymentRecord(ctx context.Context, tx QueryExecutor, payload *domain.PaymentPayload) (*domain.IPayment, error)
	GetCustomerBalance(ctx context.Context, tx QueryExecutor, customerID string) (int, float64, error)
	UpdateCustomerBalance(ctx context.Context, tx QueryExecutor, payload *domain.UpdateCustomerPayload) (bool, error)
	GetCustomerRecord(ctx context.Context, tx QueryExecutor, customerID string) (*domain.ICustomer, error)
}

func NewPostgresRepository(conn *sql.DB) IPostgresRepository {
	return &postgresRepository{
		conn: conn,
	}
}

// CommitTx commits the given transaction
func (pr postgresRepository) CommitTx(tx *sql.Tx) error {
	if tx == nil {
		return fmt.Errorf("transaction is nil")
	}

	return tx.Commit()
}

// BeginTx starts a new transaction or returns the existing one if provided
func (pr *postgresRepository) BeginTx(ctx context.Context, existingTx ...*sql.Tx) (*sql.Tx, error) {
	if len(existingTx) > 0 && existingTx[0] != nil {
		return existingTx[0], nil
	}

	tx, err := pr.conn.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		slog.Error("PostgresRepo.BeginTx:: starting transaction", "error", err)
		return nil, fmt.Errorf("error starting postgres transaction: %s", err.Error())
	}
	return tx, nil
}

// RollbackTx rolls back the given transaction
func (pr postgresRepository) RollbackTx(tx *sql.Tx) error {
	if tx == nil {
		return fmt.Errorf("PostgresRepo.RollbackTx:: transaction is nil")
	}

	return tx.Rollback()
}

// GetPaymentRecord retrieves a payment by transaction reference
func (pr *postgresRepository) GetPaymentRecord(ctx context.Context, tx QueryExecutor, txRef string) (*domain.IPayment, error) {
	if tx == nil {
		tx = pr.conn
	}

	var payment domain.IPayment

	err := tx.QueryRowContext(ctx, `
		SELECT * 
		FROM payments 
		WHERE transaction_reference = $1
	`, txRef).Scan(&payment)

	if err == sql.ErrNoRows {
		return nil, nil
	} else if err != nil {
		slog.Error("PostgresRepo.GetPaymentRecord:: fetching payment", "error", err)
		return nil, fmt.Errorf("error fetching payment: %s", err.Error())
	}

	return &payment, nil
}

// InsertPaymentRecord inserts a payment record into the database
func (pr *postgresRepository) InsertPaymentRecord(ctx context.Context, tx QueryExecutor, payload *domain.PaymentPayload) (*domain.IPayment, error) {
	if tx == nil {
		tx = pr.conn
	}

	var paymentModel domain.IPayment

	// Parse amount
	var amount float64
	fmt.Sscanf(payload.TransactionAmount, "%f", &amount)

	// Parse transaction date
	txDate, err := time.Parse("2006-01-02 15:04:05", payload.TransactionDate)
	if err != nil {
		log.Printf("Error parsing date: %v", err)
		txDate = time.Now()
	}

	err = tx.QueryRowContext(ctx, `
		INSERT INTO payments (
			customer_id, transaction_reference, transaction_amount, 
			payment_status, transaction_date, processed_at
		) VALUES ($1, $2, $3, $4, $5, NOW())
		RETURNING id, customer_id, payment_status, transaction_amount, transaction_date, 
		transaction_reference, processed_at, created_at
	`, payload.CustomerID, payload.TransactionReference, amount,
		payload.PaymentStatus, txDate).Scan(&paymentModel.ID, &paymentModel.CustomerID, &paymentModel.PaymentStatus,
		&paymentModel.TransactionAmount, &paymentModel.TransactionDate, &paymentModel.TransactionReference,
		&paymentModel.ProcessedAt, &paymentModel.CreatedAt)

	if err != nil {
		if pr.isDuplicateError(err) {
			log.Printf("Duplicate payment detected in DB: %s", payload.TransactionReference)
			return nil, nil // Not an error, already processed
		}
		slog.Error("PostgresRepo.InsertPaymentRecord:: inserting payment", "error", err)
		return nil, fmt.Errorf("error inserting payment: %s", err.Error())
	}

	return &paymentModel, nil
}

// isDuplicateError checks if the error is a duplicate key violation
func (pr postgresRepository) isDuplicateError(err error) bool {
	return err != nil && (err.Error() == "pq: duplicate key value violates unique constraint \"payments_transaction_reference_key\"" ||
		err.Error() == "UNIQUE constraint failed: payments.transaction_reference")
}

// GetCustomerBalance retrieves the current version and outstanding balance for a customer. Create new record with default values if not found
func (pr *postgresRepository) GetCustomerBalance(ctx context.Context, tx QueryExecutor, customerID string) (int, float64, error) {
	if tx == nil {
		tx = pr.conn
	}

	var currentVersion int
	var currentBalance float64

	err := tx.QueryRowContext(ctx, `
		SELECT version, outstanding_balance 
		FROM customers 
		WHERE id = $1
	`, customerID).Scan(&currentVersion, &currentBalance)

	if err == sql.ErrNoRows {
		// Customer doesn't exist, create with default values
		err = pr.createDefaultCustomer(ctx, tx, customerID)
		if err != nil {
			return 0, 0, err
		}
	} else if err != nil {
		slog.Error("PostgresRepo.GetCustomerBalance:: fetching customer balance", "error", err)
		return 0, 0, fmt.Errorf("error fetching customer: %s", err.Error())
	}

	return currentVersion, currentBalance, nil
}

// createDefaultCustomer creates a customer with default values
func (pr *postgresRepository) createDefaultCustomer(ctx context.Context, tx QueryExecutor, customerID string) error {
	if tx == nil {
		tx = pr.conn
	}

	_, err := tx.ExecContext(ctx, `
		INSERT INTO customers (
			id, asset_value, term_weeks, outstanding_balance, 
			total_paid, version, created_at, updated_at
		) VALUES ($1, 1000000.00, 50, 1000000.00, 0.00, 0, NOW(), NOW())
	`, customerID)

	if err != nil {
		slog.Error("PostgresRepo.createDefaultCustomer:: creating default customer", "error", err)
		return fmt.Errorf("error creating default customer: %s", err.Error())
	}
	return nil
}

// UpdateCustomerBalance updates the customer's balance with optimistic locking
func (pr *postgresRepository) UpdateCustomerBalance(ctx context.Context, tx QueryExecutor, payload *domain.UpdateCustomerPayload) (bool, error) {
	if tx == nil {
		tx = pr.conn
	}

	result, err := tx.ExecContext(ctx, `
		UPDATE customers 
		SET outstanding_balance = GREATEST(outstanding_balance - $1, 0),
			total_paid = total_paid + $1,
			updated_at = NOW(),
			version = version + 1
		WHERE id = $2 AND version = $3
	`, payload.Amount, payload.CustomerID, payload.CurrentVersion)

	if err != nil {
		slog.Error("PostgresRepo.UpdateCustomerBalance:: updating customer", "error", err)
		return false, fmt.Errorf("error updating customer: %s", err.Error())
	}

	rowsAffected, err := result.RowsAffected()
	if err != nil {
		slog.Error("PostgresRepo.UpdateCustomerBalance:: getting rows affected", "error", err)
		return false, fmt.Errorf("error getting rows affected: %s", err.Error())
	}

	return rowsAffected > 0, nil
}

// GetCustomerRecord retrieves a customer by ID
func (pr *postgresRepository) GetCustomerRecord(ctx context.Context, tx QueryExecutor, customerID string) (*domain.ICustomer, error) {
	if tx == nil {
		tx = pr.conn
	}

	var customer domain.ICustomer

	err := tx.QueryRowContext(ctx, `
		SELECT 
			id, asset_value, outstanding_balance, 
			total_paid, version, term_weeks, created_at, updated_at 
		FROM customers 
		WHERE id = $1
	`, customerID).Scan(&customer.ID, &customer.AssetValue, &customer.OutstandingBalance,
		&customer.TotalPaid, &customer.Version, &customer.TermWeeks, &customer.CreatedAt, &customer.UpdatedAt)

	if err == sql.ErrNoRows {
		return nil, nil
	} else if err != nil {
		slog.Error("PostgresRepo.GetCustomerRecord:: fetching customer", "error", err)
		return nil, fmt.Errorf("error fetching customer: %s", err.Error())
	}

	return &customer, nil
}
