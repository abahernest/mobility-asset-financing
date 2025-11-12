package application

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"log/slog"
	"net/http"

	"github.com/abahernest/mobility-asset-financing/domain"
	"github.com/abahernest/mobility-asset-financing/utils"
)

// ProcessPayment handles the payment processing with idempotency
func (uc *Application) ProcessPayment(ctx context.Context, payload *domain.PaymentPayload) (*domain.PaymentResponse, error) {

	// Check idempotency using Redis
	idempotencyKey := fmt.Sprintf("payment:%s", payload.TransactionReference)
	exists, err := uc.redisRepo.SetIdempotencyKey(ctx, idempotencyKey)
	if err != nil {
		return nil, err
	}

	if !exists {
		// Payment already processed
		return nil, &utils.ErrorResponse{Status: http.StatusConflict, Message: "Payment already processed"}
	}

	// Publish payment event
	if err := uc.queueRepo.PushPaymentEvent(ctx, payload); err != nil {
		return nil, err
	}

	// Return immediate acknowledgment
	return &domain.PaymentResponse{
		Status:  "accepted",
		Message: "Payment is being processed",
	}, nil
}

// processPaymentAsync handles actual payment processing
func (uc *Application) processPaymentAsync(ctx context.Context, payload domain.PaymentPayload) error {
	// Parse amount
	var amount float64
	fmt.Sscanf(payload.TransactionAmount, "%f", &amount)

	// Start DB transaction
	tx, err := uc.postgresRepo.BeginTx(ctx)
	if err != nil {
		return fmt.Errorf("error starting transaction: %w", err)
	}
	defer uc.postgresRepo.RollbackTx(tx)

	// check for duplicate payment
	existingPayment, err := uc.postgresRepo.GetPaymentRecord(ctx, tx, payload.TransactionReference)
	if err != nil {
		slog.Error("processPaymentAsync:: checking existing payment", "error", err)
		return fmt.Errorf("error checking existing payment: %s", err.Error())
	}

	if existingPayment != nil {
		slog.Info("Duplicate payment detected in DB", "transaction_reference", payload.TransactionReference)
		return nil // Not an error, already processed
	}

	// Insert payment record (handles duplicate via unique constraint)
	_, err = uc.postgresRepo.InsertPaymentRecord(ctx, tx, &payload)
	if err != nil {
		return err
	}

	// Update customer balance with optimistic locking
	MAX_RETRIES := 5
	BACKOFF_MS := 10
	err = utils.RetryOperation(MAX_RETRIES, BACKOFF_MS, func() error {
		// Get current customer wallet version
		curVersion, _, err := uc.postgresRepo.GetCustomerBalance(ctx, tx, payload.CustomerID)
		if err != nil {
			return err
		}

		// Update customer balance
		ok, err := uc.postgresRepo.UpdateCustomerBalance(ctx, tx, &domain.UpdateCustomerPayload{
			CustomerID:     payload.CustomerID,
			Amount:         amount,
			CurrentVersion: curVersion,
		})
		if err != nil {
			return err
		}

		if !ok {
			return fmt.Errorf("version conflict")
		}

		return nil
	})

	if err != nil {
		slog.Error("Error updating customer balance", "error", err)
		return err
	}

	// Commit transaction
	if err := uc.postgresRepo.CommitTx(tx); err != nil {
		slog.Error("Error committing transaction", "error", err)
		return fmt.Errorf("error committing transaction: %s", err.Error())
	}

	slog.Info("Payment processed successfully", "transaction_reference", payload.TransactionReference, "customer_id", payload.CustomerID, "amount", amount)
	return nil
}

// GetCustomer retrieves customer's details
func (uc *Application) GetCustomer(ctx context.Context, id string) (*domain.ICustomer, error) {

	return uc.postgresRepo.GetCustomerRecord(ctx, nil, id)
}

// StartPaymentConsumer starts consuming payment events from RabbitMQ
func (uc *Application) StartPaymentConsumer() error {
	msgs, err := uc.queueRepo.PullPaymentEvents()
	if err != nil {
		return err
	}

	// Start consumer in a goroutine
	go func() {
		for d := range msgs {
			var payload domain.PaymentPayload

			if err := json.Unmarshal(d.Body, &payload); err != nil {
				log.Printf("Error unmarshaling payment event: %v", err)
				d.Nack(false, true) // nack and requeue
				continue
			}

			ctx := context.Background()
			log.Printf("Processing payment event: %s", payload.TransactionReference)
			if err := uc.processPaymentAsync(ctx, payload); err != nil {
				log.Printf("Error processing payment: %v", err)
				d.Nack(false, true) // nack and requeue on error
			} else {
				d.Ack(false) // acknowledge successful processing
			}
		}
	}()

	log.Println("Payment consumer started")
	return nil
}
