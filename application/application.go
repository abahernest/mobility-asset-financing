package application

import (
	"context"
	"database/sql"

	"github.com/abahernest/mobility-asset-financing/domain"
	"github.com/abahernest/mobility-asset-financing/repository"
	"github.com/go-redis/redis/v8"
	amqp "github.com/rabbitmq/amqp091-go"
)

type IApplication interface {
	ProcessPayment(ctx context.Context, payload *domain.PaymentPayload) (*domain.PaymentResponse, error)
	GetCustomer(ctx context.Context, id string) (*domain.ICustomer, error)
	StartPaymentConsumer() error
}

type Application struct {
	postgresRepo repository.IPostgresRepository
	queueRepo    repository.IQueueRepository
	redisRepo    repository.IRedisRepository
}

func NewApplication(db *sql.DB, rdb *redis.Client, conn *amqp.Connection, ch *amqp.Channel) IApplication {

	postgresRepo := repository.NewPostgresRepository(db)
	queueRepo := repository.NewQueueRepository(conn, ch)
	redisRepo := repository.NewRedisRepository(rdb)

	return &Application{
		postgresRepo: postgresRepo,
		queueRepo:    queueRepo,
		redisRepo:    redisRepo,
	}
}
