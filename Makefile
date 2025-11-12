.PHONY: help build run test clean docker-up docker-down load-test migrate

# Variables
APP_NAME=payment-api
DOCKER_COMPOSE=docker-compose
GO=go

# Default target
help:
	@echo "Available commands:"
	@echo "  make build        - Build the application"
	@echo "  make run          - Run the application locally"
	@echo "  make test         - Run unit tests"
	@echo "  make test-coverage - Run tests with coverage"
	@echo "  make docker-up    - Start Docker containers"
	@echo "  make docker-down  - Stop Docker containers"
	@echo "  make docker-restart - Rebuild and restart Docker containers"
	@echo "  make docker-logs  - View Docker logs for the API service"
	@echo "  make seed         - Seed test data into the database"
	@echo "  make migrate      - Run database migrations"
	@echo "  make load-test    - Run load tests with K6"
	@echo "  make clean        - Clean build artifacts"
	@echo "  make lint         - Run linter"
	@echo "  make bench        - Run benchmarks"

build:
	@echo "Building $(APP_NAME)..."
	$(GO) build -o $(APP_NAME) .
	@echo "Build complete!"

run:
	@echo "Starting $(APP_NAME)..."
	$(GO) run main.go

# Install dependencies
deps:
	@echo "Installing dependencies..."
	$(GO) mod download
	$(GO) mod tidy

test:
	@echo "Running tests..."
	$(GO) test -v -race ./...

test-coverage:
	@echo "Running tests with coverage..."
	$(GO) test -v -race -coverprofile=coverage.out ./...
	$(GO) tool cover -html=coverage.out -o coverage.html
	@echo "Coverage report generated: coverage.html"

# Run benchmarks
bench:
	@echo "Running benchmarks..."
	$(GO) test -bench=. -benchmem ./...

lint:
	@echo "Running linter..."
	golangci-lint run ./...

docker-up:
	@echo "Starting Docker services..."
	$(DOCKER_COMPOSE) up -d
	@echo "Waiting for services to be healthy..."
	@sleep 10
	@echo "Services ready!"

# Start with monitoring
docker-up-monitoring:
	@echo "Starting Docker services with monitoring..."
	$(DOCKER_COMPOSE) --profile monitoring up -d

docker-down:
	@echo "Stopping Docker services..."
	$(DOCKER_COMPOSE) down

# Rebuild and restart Docker services
docker-restart: docker-down docker-up

docker-logs:
	$(DOCKER_COMPOSE) logs -f api

# Run database migrations
migrate:
	@echo "Running database migrations..."
	psql -h localhost -U postgres -d mobility -f migrations/schema.sql
	@echo "Migrations complete!"

# Seed test data
seed:
	@echo "Seeding test data..."
	psql -h localhost -U postgres -d mobility -c "\
		INSERT INTO customers (id, outstanding_balance, total_paid) VALUES \
		('GIG00001', 1000000.00, 0.00), \
		('GIG00002', 850000.00, 150000.00), \
		('GIG00003', 500000.00, 500000.00) \
		('GIG00004', 1000000.00, 0.00), \
		('GIG00005', 1000000.00, 0.00) \
		ON CONFLICT (id) DO NOTHING;"
	@echo "Test data seeded!"

# Run load tests
load-test:
	@echo "Running load tests..."
	k6 run loadtest.js

# Run smoke test
smoke-test:
	@echo "Running smoke test..."
	k6 run --vus 10 --duration 30s loadtest.js

# Run stress test
stress-test:
	@echo "Running stress test..."
	k6 run --env TEST_TYPE=stress loadtest.js

# Run spike test
spike-test:
	@echo "Running spike test..."
	k6 run --env TEST_TYPE=spike loadtest.js

# Clean build artifacts
clean:
	@echo "Cleaning..."
	rm -f $(APP_NAME)
	rm -f coverage.out coverage.html
	rm -rf vendor/
	$(GO) clean
	@echo "Clean complete!"

# Format code
fmt:
	@echo "Formatting code..."
	$(GO) fmt ./...

# Check code for security issues
security-check:
	@echo "Running security checks..."
	gosec ./...

# Generate API documentation
docs:
	@echo "Generating API documentation..."
	swag init
	@echo "Documentation generated!"

# Run all checks before commit
pre-commit: fmt lint test
	@echo "Pre-commit checks passed!"

# Quick development setup
dev-setup: deps docker-up migrate seed
	@echo "Development environment ready!"
	@echo "API running at: http://localhost:8080"
	@echo "PostgreSQL at: localhost:5432"
	@echo "Redis at: localhost:6379"

# Production build
prod-build:
	@echo "Building production binary..."
	CGO_ENABLED=0 GOOS=linux $(GO) build -a -installsuffix cgo -ldflags '-w -s' -o $(APP_NAME) .
	@echo "Production build complete!"

# Check service health
health-check:
	@echo "Checking service health..."
	@curl -s http://localhost:8080/health | jq .

# Monitor Redis
redis-monitor:
	redis-cli -h localhost -p 6379 MONITOR


# View database stats
db-stats:
	@echo "Database Statistics:"
	@psql -h localhost -U postgres -d mobility -c "\
		SELECT \
			(SELECT COUNT(*) FROM customers) as total_customers, \
			(SELECT COUNT(*) FROM payments) as total_payments, \
			(SELECT SUM(transaction_amount) FROM payments WHERE payment_status='COMPLETE') as total_amount_paid;"


# Watch for file changes and restart
watch:
	@echo "Watching for changes..."
	air -c .air.toml
