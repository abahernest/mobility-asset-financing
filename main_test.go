package main

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/go-redis/redis/v8"
	"github.com/gorilla/mux"
	_ "github.com/lib/pq"
	"github.com/stretchr/testify/assert"
)

// Test setup
func setupTestDB(t *testing.T) (*sql.DB, *redis.Client, func()) {
	// Use test database
	db, err := sql.Open("postgres",
		"host=localhost port=5432 user=postgres password=postgres dbname=mobility_test sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}

	// Clean up any existing tables
	db.Exec("DROP TABLE IF EXISTS payments CASCADE")
	db.Exec("DROP TABLE IF EXISTS customers CASCADE")

	// Create tables
	schema := `
		CREATE TABLE IF NOT EXISTS customers (
			id VARCHAR(50) PRIMARY KEY,
			asset_value DECIMAL(15,2) DEFAULT 1000000.00,
			term_weeks INT DEFAULT 50,
			outstanding_balance DECIMAL(15,2) DEFAULT 1000000.00,
			total_paid DECIMAL(15,2) DEFAULT 0.00,
			version INT DEFAULT 0,
			created_at TIMESTAMP DEFAULT NOW(),
			updated_at TIMESTAMP DEFAULT NOW()
		);

		CREATE TABLE IF NOT EXISTS payments (
			id BIGSERIAL PRIMARY KEY,
			customer_id VARCHAR(50),
			transaction_reference VARCHAR(100) UNIQUE,
			transaction_amount DECIMAL(15,2),
			payment_status VARCHAR(20),
			transaction_date TIMESTAMP,
			processed_at TIMESTAMP DEFAULT NOW(),
			created_at TIMESTAMP DEFAULT NOW()
		);
	`
	_, err = db.Exec(schema)
	if err != nil {
		t.Fatal(err)
	}

	// Redis client
	rdb := redis.NewClient(&redis.Options{
		Addr: "localhost:6379",
		DB:   1, // Use separate DB for tests
	})
	rdb.FlushDB(rdb.Context())

	cleanup := func() {
		db.Exec("DROP TABLE IF EXISTS payments CASCADE")
		db.Exec("DROP TABLE IF EXISTS customers CASCADE")
		db.Close()
		rdb.FlushDB(rdb.Context())
		rdb.Close()
	}

	return db, rdb, cleanup
}

// TestProcessPaymentAsync_Success tests successful asynchronous payment processing
func TestProcessPaymentAsync_Success(t *testing.T) {
	db, rdb, cleanup := setupTestDB(t)
	defer cleanup()

	service := NewPaymentService(db, rdb, nil, nil)

	// Create test customer
	_, err := db.Exec(`
		INSERT INTO customers (id, outstanding_balance, total_paid, version) 
		VALUES ('GIGM0001', 1000000.00, 0.00, 0)
	`)
	assert.NoError(t, err)

	payload := PaymentPayload{
		CustomerID:           "GIGM0001",
		PaymentStatus:        "COMPLETE",
		TransactionAmount:    "50000",
		TransactionDate:      "2025-11-07 14:54:16",
		TransactionReference: "ASYNC_TEST_001",
	}

	err = service.processPaymentAsync(payload)
	assert.NoError(t, err)

	// Verify payment recorded
	var count int
	db.QueryRow("SELECT COUNT(*) FROM payments WHERE transaction_reference = $1",
		payload.TransactionReference).Scan(&count)
	assert.Equal(t, 1, count)

	// Verify customer balance updated
	var totalPaid, outstanding float64
	db.QueryRow("SELECT total_paid, outstanding_balance FROM customers WHERE id = $1",
		"GIGM0001").Scan(&totalPaid, &outstanding)
	assert.Equal(t, 50000.0, totalPaid)
	assert.Equal(t, 950000.0, outstanding)
}

// TestProcessPaymentAsync_DuplicatePayment tests duplicate payment handling
func TestProcessPaymentAsync_DuplicatePayment(t *testing.T) {
	db, rdb, cleanup := setupTestDB(t)
	defer cleanup()

	service := NewPaymentService(db, rdb, nil, nil)

	_, err := db.Exec(`
		INSERT INTO customers (id, outstanding_balance, total_paid, version) 
		VALUES ('GIGM0001', 1000000.00, 0.00, 0)
	`)
	assert.NoError(t, err)

	payload := PaymentPayload{
		CustomerID:           "GIGM0001",
		PaymentStatus:        "COMPLETE",
		TransactionAmount:    "50000",
		TransactionDate:      "2025-11-07 14:54:16",
		TransactionReference: "DUPLICATE_ASYNC_TEST",
	}

	err1 := service.processPaymentAsync(payload)
	assert.NoError(t, err1)

	err2 := service.processPaymentAsync(payload)
	assert.NoError(t, err2)

	// Verify only one payment was recorded
	var paymentCount int
	db.QueryRow("SELECT COUNT(*) FROM payments WHERE transaction_reference = $1",
		payload.TransactionReference).Scan(&paymentCount)
	assert.Equal(t, 1, paymentCount)
}

// TestProcessPaymentAsync_CustomerCreation tests automatic customer creation
func TestProcessPaymentAsync_CustomerCreation(t *testing.T) {
	db, rdb, cleanup := setupTestDB(t)
	defer cleanup()

	service := NewPaymentService(db, rdb, nil, nil)

	payload := PaymentPayload{
		CustomerID:           "NEW_CUSTOMER_001",
		PaymentStatus:        "COMPLETE",
		TransactionAmount:    "100000",
		TransactionDate:      "2025-11-07 14:54:16",
		TransactionReference: "NEW_CUST_TEST",
	}

	err := service.processPaymentAsync(payload)
	assert.NoError(t, err)

	// Verify customer was created with default values
	var assetValue, outstanding float64
	err = db.QueryRow("SELECT asset_value, outstanding_balance FROM customers WHERE id = $1",
		"NEW_CUSTOMER_001").Scan(&assetValue, &outstanding)
	assert.NoError(t, err)
	assert.Equal(t, 1000000.0, assetValue)
	assert.Equal(t, 900000.0, outstanding)
}

// TestProcessPayment_Idempotency tests Redis idempotency check
// func TestProcessPayment_Idempotency(t *testing.T) {
// 	db, rdb, cleanup := setupTestDB(t)
// 	defer cleanup()

// 	service := NewPaymentService(db, rdb, nil, nil)

// 	// Simulate setting the idempotency key in Redis manually (as ProcessPayment would do)
// 	idempotencyKey := "payment:IDEMPOTENCY_TEST"
// 	rdb.SetNX(rdb.Context(), idempotencyKey, "1", time.Hour)

// 	payload := PaymentPayload{
// 		CustomerID:           "GIGM0001",
// 		PaymentStatus:        "COMPLETE",
// 		TransactionAmount:    "50000",
// 		TransactionDate:      "2025-11-07 14:54:16",
// 		TransactionReference: "IDEMPOTENCY_TEST",
// 	}

// 	body, _ := json.Marshal(payload)

// 	// Try to process - should get conflict due to Redis key already existing
// 	req := httptest.NewRequest("POST", "/api/v1/payments", bytes.NewReader(body))
// 	rec := httptest.NewRecorder()
// 	service.ProcessPayment(rec, req)

// 	assert.Equal(t, http.StatusConflict, rec.Code)

// 	var resp PaymentResponse
// 	json.Unmarshal(rec.Body.Bytes(), &resp)
// 	assert.Equal(t, "duplicate", resp.Status)
// }

// TestProcessPayment_InvalidPayload tests payload validation
func TestProcessPayment_InvalidPayload(t *testing.T) {
	db, rdb, cleanup := setupTestDB(t)
	defer cleanup()

	service := NewPaymentService(db, rdb, nil, nil)

	testCases := []struct {
		name    string
		payload PaymentPayload
	}{
		{
			name: "Missing customer ID",
			payload: PaymentPayload{
				PaymentStatus:        "COMPLETE",
				TransactionAmount:    "50000",
				TransactionReference: "REF001",
			},
		},
		{
			name: "Missing transaction reference",
			payload: PaymentPayload{
				CustomerID:        "GIGM0001",
				PaymentStatus:     "COMPLETE",
				TransactionAmount: "50000",
			},
		},
		{
			name: "Missing transaction amount",
			payload: PaymentPayload{
				CustomerID:           "GIGM0001",
				PaymentStatus:        "COMPLETE",
				TransactionReference: "REF001",
			},
		},
		{
			name: "Non-COMPLETE status",
			payload: PaymentPayload{
				CustomerID:           "GIGM0001",
				PaymentStatus:        "PENDING",
				TransactionAmount:    "50000",
				TransactionReference: "REF001",
			},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			body, _ := json.Marshal(tc.payload)
			req := httptest.NewRequest("POST", "/api/v1/payments", bytes.NewReader(body))
			rec := httptest.NewRecorder()

			service.ProcessPayment(rec, req)
			assert.Equal(t, http.StatusBadRequest, rec.Code)
		})
	}
}

// TestGetCustomerBalance tests balance retrieval
func TestGetCustomerBalance(t *testing.T) {
	db, rdb, cleanup := setupTestDB(t)
	defer cleanup()

	service := NewPaymentService(db, rdb, nil, nil)

	_, err := db.Exec(`
		INSERT INTO customers (id, outstanding_balance, total_paid) 
		VALUES ('GIGM0001', 750000.00, 250000.00)
	`)
	assert.NoError(t, err)

	router := mux.NewRouter()
	router.HandleFunc("/api/v1/customers/{customer_id}/balance", service.GetCustomerBalance)

	req := httptest.NewRequest("GET", "/api/v1/customers/GIGM0001/balance", nil)
	rec := httptest.NewRecorder()

	router.ServeHTTP(rec, req)

	assert.Equal(t, http.StatusOK, rec.Code)

	var result map[string]interface{}
	json.Unmarshal(rec.Body.Bytes(), &result)

	assert.Equal(t, "GIGM0001", result["customer_id"])
	assert.Equal(t, 750000.0, result["outstanding_balance"])
	assert.Equal(t, 250000.0, result["total_paid"])
}

// TestGetCustomerBalance_NotFound tests balance retrieval for non-existent customer
func TestGetCustomerBalance_NotFound(t *testing.T) {
	db, rdb, cleanup := setupTestDB(t)
	defer cleanup()

	service := NewPaymentService(db, rdb, nil, nil)

	router := mux.NewRouter()
	router.HandleFunc("/api/v1/customers/{customer_id}/balance", service.GetCustomerBalance)

	req := httptest.NewRequest("GET", "/api/v1/customers/NONEXISTENT/balance", nil)
	rec := httptest.NewRecorder()

	router.ServeHTTP(rec, req)

	assert.Equal(t, http.StatusNotFound, rec.Code)

	var resp PaymentResponse
	json.Unmarshal(rec.Body.Bytes(), &resp)
	assert.Equal(t, "error", resp.Status)
}

// TestConcurrentPayments tests concurrent payment processing
func TestConcurrentPayments(t *testing.T) {
	db, rdb, cleanup := setupTestDB(t)
	defer cleanup()

	service := NewPaymentService(db, rdb, nil, nil)

	_, err := db.Exec(`
		INSERT INTO customers (id, outstanding_balance, total_paid, version) 
		VALUES ('GIGM0001', 1000000.00, 0.00, 0)
	`)
	assert.NoError(t, err)

	numPayments := 80
	paymentAmount := 5000.0
	done := make(chan bool, numPayments)

	for i := 0; i < numPayments; i++ {
		go func(idx int) {
			payload := PaymentPayload{
				CustomerID:           "GIGM0001",
				PaymentStatus:        "COMPLETE",
				TransactionAmount:    "5000",
				TransactionDate:      time.Now().Format("2006-01-02 15:04:05"),
				TransactionReference: fmt.Sprintf("VPAY_CONCURRENT_%d", idx),
			}

			service.processPaymentAsync(payload)
			done <- true
		}(i)
	}

	for i := 0; i < numPayments; i++ {
		<-done
	}

	var totalPaid, outstandingBalance float64
	db.QueryRow("SELECT total_paid, outstanding_balance FROM customers WHERE id = 'GIGM0001'").
		Scan(&totalPaid, &outstandingBalance)

	expectedTotal := paymentAmount * float64(numPayments)
	assert.Equal(t, expectedTotal, totalPaid)
	assert.Equal(t, 1000000.0-expectedTotal, outstandingBalance)
}

// BenchmarkProcessPaymentAsync benchmarks async payment processing
func BenchmarkProcessPaymentAsync(b *testing.B) {
	db, err := sql.Open("postgres",
		"host=localhost port=5432 user=postgres password=postgres dbname=mobility_test sslmode=disable")
	if err != nil {
		b.Fatal(err)
	}
	defer db.Close()

	rdb := redis.NewClient(&redis.Options{
		Addr: "localhost:6379",
		DB:   1,
	})
	defer rdb.Close()

	service := NewPaymentService(db, rdb, nil, nil)

	db.Exec(`
		INSERT INTO customers (id, outstanding_balance, total_paid, version) 
		VALUES ('BENCH_CUSTOMER', 1000000000.00, 0.00, 0)
		ON CONFLICT (id) DO NOTHING
	`)

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		payload := PaymentPayload{
			CustomerID:           "BENCH_CUSTOMER",
			PaymentStatus:        "COMPLETE",
			TransactionAmount:    "50000",
			TransactionDate:      time.Now().Format("2006-01-02 15:04:05"),
			TransactionReference: fmt.Sprintf("BENCH_ASYNC_%d", i),
		}

		service.processPaymentAsync(payload)
	}
}

// BenchmarkValidatePayload benchmarks payload validation
func BenchmarkValidatePayload(b *testing.B) {
	db, err := sql.Open("postgres",
		"host=localhost port=5432 user=postgres password=postgres dbname=mobility_test sslmode=disable")
	if err != nil {
		b.Fatal(err)
	}
	defer db.Close()

	rdb := redis.NewClient(&redis.Options{
		Addr: "localhost:6379",
		DB:   1,
	})
	defer rdb.Close()

	service := NewPaymentService(db, rdb, nil, nil)

	payload := PaymentPayload{
		CustomerID:           "BENCH_CUSTOMER",
		PaymentStatus:        "COMPLETE",
		TransactionAmount:    "50000",
		TransactionReference: "BENCH_REF",
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		service.validatePayload(&payload)
	}
}
