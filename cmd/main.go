package main

import (
	"log"
	"log/slog"
	"net/http"
	"os"

	"github.com/abahernest/mobility-asset-financing/application"
	"github.com/abahernest/mobility-asset-financing/delivery"
	"github.com/abahernest/mobility-asset-financing/repository"
	"github.com/joho/godotenv"
)

func init() {
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{
		Level: slog.LevelInfo,
	})))

	// Load .env file if it exists
	_ = godotenv.Load()
}

func main() {
	// Postgres connection
	db, err := repository.ConnectPostgres()
	if err != nil {
		log.Fatal("Failed to connect to database:", err)
	}
	defer db.Close()

	// Redis connection
	rdb, err := repository.ConnectRedis()
	if err != nil {
		log.Fatal("Failed to connect to Redis:", err)
	}
	defer rdb.Close()

	// RabbitMQ connection
	conn, ch, err := repository.ConnectRabbitMQ()
	if err != nil {
		log.Fatal("Failed to connect to RabbitMQ:", err)
	}
	defer ch.Close()
	defer conn.Close()

	// Initialize Application
	app := application.NewApplication(db, rdb, conn, ch)

	// Start RabbitMQ consumer
	if err := app.StartPaymentConsumer(); err != nil {
		log.Fatal("Failed to start payment consumer:", err)
	}

	// Setup routes
	router := delivery.HttpRouter(app)

	// Start server
	log.Println("Server starting on :8080")
	log.Fatal(http.ListenAndServe(":8080", router))
}
