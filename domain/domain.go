package domain

import "time"

// PaymentPayload represents incoming payment notification
type PaymentPayload struct {
	CustomerID           string `json:"customer_id" valid:"required"`
	PaymentStatus        string `json:"payment_status" valid:"required,in(COMPLETE|PENDING|FAILED)~payment_status should be one of COMPLETE PENDING FAILED"`
	TransactionAmount    string `json:"transaction_amount" valid:"required,numeric"`
	TransactionDate      string `json:"transaction_date" valid:"required,timestamp~transaction_date must be in 'YYYY-MM-DD HH:MM:SS' format"`
	TransactionReference string `json:"transaction_reference" valid:"required"`
}

// PaymentResponse represents API response
type PaymentResponse struct {
	Status             string  `json:"status"`
	Message            string  `json:"message"`
	TransactionRef     string  `json:"transaction_reference"`
	OutstandingBalance float64 `json:"outstanding_balance,omitempty"`
}

type IPayment struct {
	ID                   int        `json:"id" db:"id"`
	CustomerID           string     `json:"customer_id" db:"customer_id"`
	PaymentStatus        string     `json:"payment_status" db:"payment_status"`
	TransactionAmount    float64    `json:"transaction_amount" db:"transaction_amount"`
	TransactionDate      string     `json:"transaction_date" db:"transaction_date"`
	TransactionReference string     `json:"transaction_reference" db:"transaction_reference"`
	ProcessedAt          *time.Time `json:"processed_at" db:"processed_at"`
	CreatedAt            time.Time  `json:"created_at" db:"created_at"`
}

type ICustomer struct {
	ID                 string    `json:"id" db:"id"`
	AssetValue         float64   `json:"asset_value" db:"asset_value"`
	OutstandingBalance float64   `json:"outstanding_balance" db:"outstanding_balance"`
	TotalPaid          float64   `json:"total_paid" db:"total_paid"`
	Version            int       `json:"version" db:"version"`
	TermWeeks          int       `json:"term_weeks" db:"term_weeks"`
	CreatedAt          time.Time `json:"created_at" db:"created_at"`
	UpdatedAt          time.Time `json:"updated_at" db:"updated_at"`
}

type UpdateCustomerPayload struct {
	CustomerID     string
	Amount         float64
	CurrentVersion int
}
