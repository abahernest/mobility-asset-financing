CREATE DATABASE mobility;
CREATE DATABASE mobility_test;

CREATE TABLE customers (
    id VARCHAR(50) PRIMARY KEY,
    asset_value DECIMAL(15,2) NOT NULL DEFAULT 1000000.00,
    term_weeks INT NOT NULL DEFAULT 50,
    outstanding_balance DECIMAL(15,2) NOT NULL DEFAULT 1000000.00,
    total_paid DECIMAL(15,2) NOT NULL DEFAULT 0.00,
    version INT NOT NULL DEFAULT 0,
    created_at TIMESTAMP NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMP NOT NULL DEFAULT NOW(),
    

    CONSTRAINT chk_outstanding_balance CHECK (outstanding_balance >= 0),
    CONSTRAINT chk_total_paid CHECK (total_paid >= 0)
);


CREATE TABLE payments (
    id BIGSERIAL PRIMARY KEY,
    customer_id VARCHAR(50) NOT NULL,
    transaction_reference VARCHAR(100) NOT NULL UNIQUE,
    transaction_amount DECIMAL(15,2) NOT NULL,
    payment_status VARCHAR(20) NOT NULL,
    transaction_date TIMESTAMP NOT NULL,
    processed_at TIMESTAMP NOT NULL DEFAULT NOW(),
    created_at TIMESTAMP NOT NULL DEFAULT NOW(),
    

    CONSTRAINT fk_customer FOREIGN KEY (customer_id) 
        REFERENCES customers(id) ON DELETE RESTRICT,
    

    CONSTRAINT chk_transaction_amount CHECK (transaction_amount > 0),
    CONSTRAINT chk_payment_status CHECK (payment_status IN ('COMPLETE', 'PENDING', 'FAILED'))
);


CREATE INDEX idx_payments_customer_id ON payments(customer_id);
CREATE INDEX idx_payments_transaction_date ON payments(transaction_date DESC);
CREATE INDEX idx_payments_processed_at ON payments(processed_at DESC);
CREATE INDEX idx_customers_updated_at ON customers(updated_at DESC);

--Partial index for active customers
CREATE INDEX idx_customers_active ON customers(id) 
    WHERE outstanding_balance > 0;

-- Seed sample data
INSERT INTO customers (id, asset_value, term_weeks, outstanding_balance, total_paid) 
VALUES 
    ('GIGM0001', 1000000.00, 50, 1000000.00, 0.00),    
    ('GIGM0002', 1000000.00, 50, 850000.00, 150000.00),
    ('GIGM0003', 1000000.00, 50, 500000.00, 500000.00),
    ('GIGM0004', 1000000.00, 50, 1000000.00, 0.00),
    ('GIGM0005', 1000000.00, 50, 1000000.00, 0.00),


-- View for payment analytics
CREATE OR REPLACE VIEW payment_summary AS
SELECT 
    c.id as customer_id,
    c.asset_value,
    c.outstanding_balance,
    c.total_paid,
    ROUND((c.total_paid / c.asset_value * 100), 2) as repayment_percentage,
    COUNT(p.id) as total_transactions,
    COALESCE(SUM(p.transaction_amount), 0) as sum_payments,
    MAX(p.transaction_date) as last_payment_date,
    CASE 
        WHEN c.outstanding_balance = 0 THEN 'FULLY_PAID'
        WHEN c.total_paid > 0 THEN 'ACTIVE'
        ELSE 'NEW'
    END as status
FROM customers c
LEFT JOIN payments p ON c.id = p.customer_id AND p.payment_status = 'COMPLETE'
GROUP BY c.id, c.asset_value, c.outstanding_balance, c.total_paid;


CREATE OR REPLACE FUNCTION get_payment_history(p_customer_id VARCHAR)
RETURNS TABLE (
    transaction_reference VARCHAR,
    amount DECIMAL,
    transaction_date TIMESTAMP,
    balance_after DECIMAL
) AS $$
BEGIN
    RETURN QUERY
    SELECT 
        p.transaction_reference,
        p.transaction_amount,
        p.transaction_date,
        c.outstanding_balance
    FROM payments p
    JOIN customers c ON p.customer_id = c.id
    WHERE p.customer_id = p_customer_id
    ORDER BY p.transaction_date DESC;
END;
$$ LANGUAGE plpgsql;
