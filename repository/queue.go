package repository

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"

	"github.com/abahernest/mobility-asset-financing/domain"
	amqp "github.com/rabbitmq/amqp091-go"
)

type queueRepository struct {
	conn *amqp.Connection
	ch   *amqp.Channel
}

type IQueueRepository interface {
	PushPaymentEvent(ctx context.Context, msg *domain.PaymentPayload) error
	PullPaymentEvents() (<-chan amqp.Delivery, error)
}

func NewQueueRepository(conn *amqp.Connection, ch *amqp.Channel) IQueueRepository {
	return &queueRepository{
		conn: conn,
		ch:   ch,
	}
}

func (qr *queueRepository) PushPaymentEvent(ctx context.Context, msg *domain.PaymentPayload) error {
	payloadBytes, err := json.Marshal(msg)
	if err != nil {
		return fmt.Errorf("failed to marshal payload: %s", err.Error())
	}

	err = qr.ch.PublishWithContext(
		ctx,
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
		slog.Error("QueueRepo.PushPaymentEvent:: publishing message", "error", err)
		return fmt.Errorf("failed to publish message: %s", err.Error())
	}

	return nil
}

func (qr *queueRepository) PullPaymentEvents() (<-chan amqp.Delivery, error) {

	msgs, err := qr.ch.Consume(
		PaymentQueueName, // queue
		"",               // consumer
		false,            // auto-ack (we'll manually ack)
		false,            // exclusive
		false,            // no-local
		false,            // no-wait
		nil,              // args
	)
	if err != nil {
		slog.Error("QueueRepo.PullPaymentEvents:: consuming messages", "error", err)
		return nil, fmt.Errorf("failed to register consumer: %s", err.Error())
	}

	return msgs, nil
}
