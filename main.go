package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"log/slog"
	"net/http"
	"os"
	"time"

	"github.com/go-redis/redis/v8"
	"github.com/gorilla/mux"
	_ "github.com/lib/pq"
	amqp "github.com/rabbitmq/amqp091-go"
	"github.com/joho/godotenv"
)


func init() {
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{
		Level: slog.LevelInfo,
	})))

	// Load .env file if it exists
	_ = godotenv.Load()
}
// PaymentPayload represents incoming payment notification
type PaymentPayload struct {
	CustomerID           string `json:"customer_id"`
	PaymentStatus        string `json:"payment_status"`
	TransactionAmount    string `json:"transaction_amount"`
	TransactionDate      string `json:"transaction_date"`
	TransactionReference string `json:"transaction_reference"`
}

// PaymentResponse represents API response
type PaymentResponse struct {
	Status             string  `json:"status"`
	Message            string  `json:"message"`
	TransactionRef     string  `json:"transaction_reference"`
	OutstandingBalance float64 `json:"outstanding_balance,omitempty"`
}

const (
	PaymentQueueName  = "payment.events"
	PaymentExchange   = "payments"
	PaymentRoutingKey = "payment.process"
)

type PaymentService struct {
	db              *sql.DB
	redis           *redis.Client
	rabbitmqConn    *amqp.Connection
	rabbitmqChannel *amqp.Channel
	ctx             context.Context
}

func NewPaymentService(db *sql.DB, rdb *redis.Client, conn *amqp.Connection, ch *amqp.Channel) *PaymentService {
	return &PaymentService{
		db:              db,
		redis:           rdb,
		rabbitmqConn:    conn,
		rabbitmqChannel: ch,
		ctx:             context.Background(),
	}
}

// ProcessPayment handles the payment processing with idempotency
func (ps *PaymentService) ProcessPayment(w http.ResponseWriter, r *http.Request) {
	var payload PaymentPayload

	if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
		respondError(w, http.StatusBadRequest, "Invalid request payload")
		return
	}

	// Validate payload
	if err := ps.validatePayload(&payload); err != nil {
		respondError(w, http.StatusBadRequest, err.Error())
		return
	}

	// Only process COMPLETE payments
	if payload.PaymentStatus != "COMPLETE" {
		slog.Warn("Ignoring non-COMPLETE payment", "payment_status", payload.PaymentStatus, "transaction_reference", payload.TransactionReference)
		respondError(w, http.StatusBadRequest, "Only COMPLETE payments are processed")
		return
	}

	// Check idempotency using Redis
	idempotencyKey := fmt.Sprintf("payment:%s", payload.TransactionReference)

	// Try to set the key with NX (only if not exists) and 24h expiry
	exists, err := ps.redis.SetNX(ps.ctx, idempotencyKey, "1", 24*time.Hour).Result()
	if err != nil {
		log.Printf("Redis error: %v", err)
		// TODO: Continue to database as fallback
	} else if !exists {
		// Payment already processed
		respondJSON(w, http.StatusConflict, PaymentResponse{
			Status:         "duplicate",
			Message:        "Payment already processed",
			TransactionRef: payload.TransactionReference,
		})
		return
	}

	// Publish payment event to RabbitMQ queue
	if err := ps.publishPaymentEvent(payload); err != nil {
		slog.Error("Error publishing payment event", "error", err)
		respondError(w, http.StatusInternalServerError, "Failed to queue payment for processing")
		return
	}

	// Return immediate acknowledgment
	respondJSON(w, http.StatusAccepted, PaymentResponse{
		Status:         "accepted",
		Message:        "Payment is being processed",
		TransactionRef: payload.TransactionReference,
	})
}

// publishPaymentEvent publishes a payment event to RabbitMQ
func (ps *PaymentService) publishPaymentEvent(payload PaymentPayload) error {
	payloadBytes, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("failed to marshal payload: %w", err)
	}

	err = ps.rabbitmqChannel.PublishWithContext(
		ps.ctx,
		PaymentExchange,   // exchange
		PaymentRoutingKey, // routing key
		false,             // mandatory
		false,             // immediate
		amqp.Publishing{
			ContentType: "application/json",
			Body:        payloadBytes,
		},
	)

	if err != nil {
		return fmt.Errorf("failed to publish message: %w", err)
	}

	log.Printf("Payment event published: %s", payload.TransactionReference)
	return nil
}

// StartConsumer starts consuming payment events from RabbitMQ
func (ps *PaymentService) StartConsumer() error {
	msgs, err := ps.rabbitmqChannel.Consume(
		PaymentQueueName, // queue
		"",               // consumer
		false,            // auto-ack (we'll manually ack)
		false,            // exclusive
		false,            // no-local
		false,            // no-wait
		nil,              // args
	)
	if err != nil {
		return fmt.Errorf("failed to register consumer: %w", err)
	}

	// Start consumer in a goroutine
	go func() {
		for d := range msgs {
			var payload PaymentPayload
			if err := json.Unmarshal(d.Body, &payload); err != nil {
				log.Printf("Error unmarshaling payment event: %v", err)
				d.Nack(false, true) // nack and requeue
				continue
			}

			log.Printf("Processing payment event: %s", payload.TransactionReference)
			if err := ps.processPaymentAsync(payload); err != nil {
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

// processPaymentAsync handles actual payment processing
func (ps *PaymentService) processPaymentAsync(payload PaymentPayload) error {
	ctx := context.Background()

	// Parse amount
	var amount float64
	fmt.Sscanf(payload.TransactionAmount, "%f", &amount)

	// Parse transaction date
	txDate, err := time.Parse("2006-01-02 15:04:05", payload.TransactionDate)
	if err != nil {
		log.Printf("Error parsing date: %v", err)
		txDate = time.Now()
	}

	// Start transaction
	tx, err := ps.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return fmt.Errorf("error starting transaction: %w", err)
	}
	defer tx.Rollback()

	// Insert payment record (handles duplicate via unique constraint)
	var paymentID int64
	err = tx.QueryRowContext(ctx, `
		INSERT INTO payments (
			customer_id, transaction_reference, transaction_amount, 
			payment_status, transaction_date, processed_at
		) VALUES ($1, $2, $3, $4, $5, NOW())
		RETURNING id
	`, payload.CustomerID, payload.TransactionReference, amount,
		payload.PaymentStatus, txDate).Scan(&paymentID)

	if err != nil {
		if isDuplicateError(err) {
			log.Printf("Duplicate payment detected in DB: %s", payload.TransactionReference)
			return nil // Not an error, already processed
		}
		return fmt.Errorf("error inserting payment: %w", err)
	}

	// Update customer balance with optimistic locking
	maxRetries := 5
	for attempt := 0; attempt < maxRetries; attempt++ {
		var currentVersion int
		var currentBalance float64

		// Get current version and balance
		err = tx.QueryRowContext(ctx, `
			SELECT version, outstanding_balance 
			FROM customers 
			WHERE id = $1
		`, payload.CustomerID).Scan(&currentVersion, &currentBalance)

		if err == sql.ErrNoRows {
			// Customer doesn't exist, create with default values
			_, err = tx.ExecContext(ctx, `
				INSERT INTO customers (
					id, asset_value, term_weeks, outstanding_balance, 
					total_paid, version, created_at, updated_at
				) VALUES ($1, 1000000.00, 50, 1000000.00, 0.00, 0, NOW(), NOW())
			`, payload.CustomerID)

			if err != nil {
				slog.Error("Error creating customer", "error", err)
				return fmt.Errorf("error creating customer: %w", err)
			}
			continue
		} else if err != nil {
			slog.Error("Error fetching customer", "error", err)
			return fmt.Errorf("error fetching customer: %w", err)
		}

		// Update with version check
		result, err := tx.ExecContext(ctx, `
			UPDATE customers 
			SET outstanding_balance = GREATEST(outstanding_balance - $1, 0),
				total_paid = total_paid + $1,
				updated_at = NOW(),
				version = version + 1
			WHERE id = $2 AND version = $3
		`, amount, payload.CustomerID, currentVersion)

		if err != nil {
			slog.Error("Error updating customer", "error", err)
			return fmt.Errorf("error updating customer: %w", err)
		}

		rowsAffected, _ := result.RowsAffected()
		if rowsAffected == 0 {
			// Version conflict, retry
			slog.Warn("Version conflict for customer", "customer_id", payload.CustomerID, "attempt", attempt+1)
			time.Sleep(time.Millisecond * 10) // Small backoff
			continue
		}

		// Success
		break
	}

	// Commit transaction
	if err := tx.Commit(); err != nil {
		slog.Error("Error committing transaction", "error", err)
		return fmt.Errorf("error committing transaction: %w", err)
	}

	slog.Info("Payment processed successfully", "transaction_reference", payload.TransactionReference, "customer_id", payload.CustomerID, "amount", amount)
	return nil
}

// GetCustomerBalance retrieves customer's current balance
func (ps *PaymentService) GetCustomerBalance(w http.ResponseWriter, r *http.Request) {
	vars := mux.Vars(r)
	customerID := vars["customer_id"]

	var outstandingBalance, totalPaid float64
	err := ps.db.QueryRowContext(ps.ctx, `
		SELECT outstanding_balance, total_paid 
		FROM customers 
		WHERE id = $1
	`, customerID).Scan(&outstandingBalance, &totalPaid)

	if err == sql.ErrNoRows {
		slog.Error("GetCustomerBalance::", "customer not found", err)
		respondError(w, http.StatusNotFound, "Customer not found")
		return
	} else if err != nil {
		slog.Error("GetCustomerBalance::", "internal server error", err)
		respondError(w, http.StatusInternalServerError, "internal error occurred when fetching balance")
		return
	}

	respondJSON(w, http.StatusOK, map[string]interface{}{
		"customer_id":         customerID,
		"outstanding_balance": outstandingBalance,
		"total_paid":          totalPaid,
		"asset_value":         1000000.00,
		"term_weeks":          50,
	})
}

// Validation helper
func (ps *PaymentService) validatePayload(p *PaymentPayload) error {
	if p.CustomerID == "" {
		return fmt.Errorf("customer_id is required")
	}
	if p.TransactionReference == "" {
		return fmt.Errorf("transaction_reference is required")
	}
	if p.TransactionAmount == "" {
		return fmt.Errorf("transaction_amount is required")
	}
	return nil
}

// Helper functions
func respondJSON(w http.ResponseWriter, status int, payload interface{}) {
	response, _ := json.Marshal(payload)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	w.Write(response)
}

func respondError(w http.ResponseWriter, status int, message string) {
	respondJSON(w, status, PaymentResponse{
		Status:  "error",
		Message: message,
	})
}

func isDuplicateError(err error) bool {
	return err != nil && (err.Error() == "pq: duplicate key value violates unique constraint \"payments_transaction_reference_key\"" ||
		err.Error() == "UNIQUE constraint failed: payments.transaction_reference")
}

// ConnectRabbitMQ establishes connection to RabbitMQ and declares queue and exchange
func ConnectRabbitMQ() (*amqp.Connection, *amqp.Channel, error) {
	rabbitmqURL := fmt.Sprintf(
		"amqp://%s:%s@%s:%s/",
		os.Getenv("RABBITMQ_USER"),
		os.Getenv("RABBITMQ_PASSWORD"),
		os.Getenv("RABBITMQ_HOST"),
		os.Getenv("RABBITMQ_PORT"),
	)

	conn, err := amqp.Dial(rabbitmqURL)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to connect to RabbitMQ: %w", err)
	}

	ch, err := conn.Channel()
	if err != nil {
		conn.Close()
		return nil, nil, fmt.Errorf("failed to open a channel: %w", err)
	}

	// Declare exchange
	err = ch.ExchangeDeclare(
		PaymentExchange, // name
		"direct",        // type
		true,            // durable
		false,           // auto-deleted
		false,           // internal
		false,           // no-wait
		nil,             // arguments
	)
	if err != nil {
		ch.Close()
		conn.Close()
		return nil, nil, fmt.Errorf("failed to declare exchange: %w", err)
	}

	// Declare queue
	q, err := ch.QueueDeclare(
		PaymentQueueName, // name
		true,             // durable
		false,            // delete when unused
		false,            // exclusive
		false,            // no-wait
		nil,              // arguments
	)
	if err != nil {
		ch.Close()
		conn.Close()
		return nil, nil, fmt.Errorf("failed to declare queue: %w", err)
	}

	// Bind queue to exchange
	err = ch.QueueBind(
		q.Name,            // queue name
		PaymentRoutingKey, // routing key
		PaymentExchange,   // exchange name
		false,             // no-wait
		nil,               // arguments
	)
	if err != nil {
		ch.Close()
		conn.Close()
		return nil, nil, fmt.Errorf("failed to bind queue: %w", err)
	}

	log.Println("RabbitMQ connection established and queue declared")
	return conn, ch, nil
}

// Main application
func main() {
	// Database connection
	db, err := sql.Open("postgres",
		"host=localhost port=5432 user=postgres password=postgres dbname=mobility sslmode=disable")
	if err != nil {
		log.Fatal("Failed to connect to database:", err)
	}
	defer db.Close()

	// Configure connection pool for high throughput
	db.SetMaxOpenConns(100)
	db.SetMaxIdleConns(25)
	db.SetConnMaxLifetime(5 * time.Minute)

	// Redis connection
	rdb := redis.NewClient(&redis.Options{
		Addr:         "localhost:6379",
		PoolSize:     100,
		MinIdleConns: 20,
	})
	defer rdb.Close()

	// RabbitMQ connection
	conn, ch, err := ConnectRabbitMQ()
	if err != nil {
		log.Fatal("Failed to connect to RabbitMQ:", err)
	}
	defer ch.Close()
	defer conn.Close()

	// Initialize service
	service := NewPaymentService(db, rdb, conn, ch)

	// Start RabbitMQ consumer
	if err := service.StartConsumer(); err != nil {
		log.Fatal("Failed to start consumer:", err)
	}

	// Setup routes
	router := mux.NewRouter()
	router.HandleFunc("/api/v1/payments", service.ProcessPayment).Methods("POST")
	router.HandleFunc("/api/v1/customers/{customer_id}/balance", service.GetCustomerBalance).Methods("GET")

	// Health check
	router.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		respondJSON(w, http.StatusOK, map[string]string{"status": "healthy"})
	}).Methods("GET")

	// Start server
	log.Println("Server starting on :8080")
	log.Fatal(http.ListenAndServe(":8080", router))
}
