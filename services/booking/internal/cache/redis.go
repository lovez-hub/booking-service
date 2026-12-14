// Package cache caches versioned PostgreSQL read models in Redis.
package cache

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"

	"room-booking/services/booking/internal/domain"
	"room-booking/services/booking/internal/repository"
)

func NewClient(addr string) *redis.Client {
	options := &redis.Options{
		Addr: addr, DialTimeout: 75 * time.Millisecond, ReadTimeout: 50 * time.Millisecond,
		WriteTimeout: 50 * time.Millisecond, PoolTimeout: 75 * time.Millisecond,
		MaxRetries: -1, DialerRetries: 1, ContextTimeoutEnabled: true,
	}
	if strings.HasPrefix(addr, "/") {
		options.Network = "unix"
	}
	return redis.NewClient(options)
}

// Source supplies a revision committed atomically with each change to a read model.
type Source interface {
	repository.RoomRepository
	RoomsVersion(context.Context) (int64, error)
	SlotsVersion(ctx context.Context, roomID string) (int64, error)
}

type rooms struct {
	Source
	client *redis.Client
	prefix string
}

func NewRooms(source Source, client *redis.Client, namespace string) repository.RoomRepository {
	if client == nil {
		return source
	}
	return &rooms{Source: source, client: client, prefix: namespace + ":v1:"}
}

func (r *rooms) Rooms(ctx context.Context, filter domain.RoomFilter) ([]domain.Room, error) {
	if !filter.Empty() {
		return r.Source.Rooms(ctx, filter)
	}
	version, err := r.RoomsVersion(ctx)
	if err != nil {
		return nil, err
	}
	key := r.prefix + "rooms:" + strconv.FormatInt(version, 10)
	return cached(ctx, r.client, key, func(ctx context.Context) ([]domain.Room, error) {
		return r.Source.Rooms(ctx, filter)
	})
}

func (r *rooms) Slots(ctx context.Context, roomID string, day time.Time) ([]domain.Slot, error) {
	version, err := r.SlotsVersion(ctx, roomID)
	if err != nil {
		return nil, err
	}
	key := r.prefix + "slots:" + roomID + ":" + day.UTC().Format(time.DateOnly) + ":" + strconv.FormatInt(version, 10)
	return cached(ctx, r.client, key, func(ctx context.Context) ([]domain.Slot, error) {
		return r.Source.Slots(ctx, roomID, day)
	})
}

func cached[T any](ctx context.Context, client *redis.Client, key string, load func(context.Context) ([]T, error)) ([]T, error) {
	raw, err := client.Get(ctx, key).Bytes()
	if err == nil {
		var items []T
		if json.Unmarshal(raw, &items) == nil {
			return items, nil
		}
	} else if !errors.Is(err, redis.Nil) {
		return load(ctx)
	}
	items, err := load(ctx)
	if err != nil {
		return nil, err
	}
	if raw, err := json.Marshal(items); err == nil {
		// Old revision keys expire naturally even when a writer or Redis restarts.
		_ = client.Set(ctx, key, raw, 2*time.Minute).Err()
	}
	return items, nil
}
