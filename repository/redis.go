package repository

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/go-redis/redis/v8"
)

type redisRepository struct {
	conn *redis.Client
}

type IRedisRepository interface {
	SetIdempotencyKey(ctx context.Context, key string) (bool, error)
}

func NewRedisRepository(conn *redis.Client) IRedisRepository {
	return &redisRepository{
		conn: conn,
	}
}

func (rr *redisRepository) SetIdempotencyKey(ctx context.Context, key string) (bool, error) {
	exists, err := rr.conn.SetNX(ctx, key, "1", 24*time.Hour).Result()
	if err != nil {
		slog.Error("RedisRepo.SetIdempotencyKey:: setting idempotency key", "error", err)
		return false, fmt.Errorf("failed to set idempotency key: %s", err.Error())
	}

	return exists, nil
}
