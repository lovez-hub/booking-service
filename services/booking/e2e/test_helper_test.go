//go:build integration

package e2e_test

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"

	"room-booking/services/booking/internal/app"
	"room-booking/services/booking/internal/cache"
	"room-booking/services/booking/internal/repository/pg"
	"room-booking/services/booking/internal/transport/http"
)

type fixture struct {
	server                *httptest.Server
	redis                 *redis.Client
	namespace             string
	pool                  *pgxpool.Pool
	admin, user           string
	room, schedule, slots string
}

func newFixture(t *testing.T) fixture {
	t.Helper()
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Fatal("TEST_DATABASE_URL is required for integration tests")
	}
	ctx := t.Context()
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		t.Fatal("invalid TEST_DATABASE_URL")
	}
	admin, err := pgx.ConnectConfig(ctx, cfg.ConnConfig.Copy())
	if err != nil {
		t.Fatalf("connect to test database: %v", err)
	}
	t.Cleanup(func() { _ = admin.Close(context.Background()) })
	namespace := "booking_test_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	schema := pgx.Identifier{namespace}.Sanitize()
	if _, err := admin.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if _, err := admin.Exec(ctx, "DROP SCHEMA "+schema+" CASCADE"); err != nil {
			t.Errorf("remove test schema: %v", err)
		}
	})
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	store := pg.New(pool)
	if err := store.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	var redisClient *redis.Client
	if addr := os.Getenv("TEST_REDIS_ADDR"); addr != "" {
		redisClient = cache.NewClient(addr)
		t.Cleanup(func() { _ = redisClient.Close() })
		if err := redisClient.Ping(ctx).Err(); err != nil {
			t.Fatalf("connect to test redis: %v", err)
		}
		t.Cleanup(func() {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			keys, err := cacheKeys(ctx, redisClient, namespace)
			if err == nil && len(keys) != 0 {
				err = redisClient.Del(ctx, keys...).Err()
			}
			if err != nil {
				t.Errorf("remove test cache: %v", err)
			}
		})
	}
	auth := httpapi.AuthConfig{SigningKey: key, Demo: true}
	server := httptest.NewServer(app.NewHandler(store, redisClient, namespace, auth))
	t.Cleanup(server.Close)
	server.Client().Timeout = 10 * time.Second
	f := fixture{server: server, pool: pool, redis: redisClient, namespace: namespace}
	login := func(role string) string {
		t.Helper()
		var result struct{ Token string }
		decode(t, f.call("POST", "/dummyLogin", "", fmt.Sprintf(`{"role":%q}`, role)), 200, &result)
		if result.Token == "" {
			t.Fatal("missing token")
		}
		return result.Token
	}
	f.user, f.admin = login("user"), login("admin")
	var result struct{ Room struct{ ID string } }
	decode(t, f.call("POST", "/rooms/create", f.admin, `{"name":"Orion","capacity":4}`), 201, &result)
	f.room = result.Room.ID
	if _, err := uuid.Parse(f.room); err != nil {
		t.Fatalf("invalid room id %q", f.room)
	}
	f.schedule = "/rooms/" + f.room + "/schedule/create"
	f.slots = "/rooms/" + f.room + "/slots/list?date="
	return f
}

func cacheKeys(ctx context.Context, client *redis.Client, namespace string) ([]string, error) {
	var keys []string
	var cursor uint64
	for {
		batch, next, err := client.Scan(ctx, cursor, namespace+":*", 100).Result()
		if err != nil {
			return nil, err
		}
		keys = append(keys, batch...)
		if next == 0 {
			return keys, nil
		}
		cursor = next
	}
}

func (f fixture) requireCacheEntry(t *testing.T, keyPrefix string) {
	t.Helper()
	if f.redis == nil {
		return
	}
	keys, err := cacheKeys(t.Context(), f.redis, f.namespace)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range keys {
		if strings.HasPrefix(key, f.namespace+":v1:"+keyPrefix) {
			return
		}
	}
	t.Fatalf("expected Redis to cache %s in the test namespace", keyPrefix)
}

type httpResult struct {
	code   int
	header http.Header
	body   []byte
	err    error
}

func (f fixture) call(method, path, token, body string) *httpResult {
	return f.callWithHeaders(method, path, token, body, nil)
}

func (f fixture) callWithHeaders(method, path, token, body string, headers http.Header) *httpResult {
	req, err := http.NewRequest(method, f.server.URL+path, strings.NewReader(body))
	if err != nil {
		return &httpResult{err: err}
	}
	if body != "" && headers.Get("Content-Type") == "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	for name, values := range headers {
		for _, value := range values {
			req.Header.Add(name, value)
		}
	}
	res, err := f.server.Client().Do(req)
	if err != nil {
		return &httpResult{err: err}
	}
	defer func() { _ = res.Body.Close() }()
	content, err := io.ReadAll(res.Body)
	return &httpResult{code: res.StatusCode, header: res.Header, body: content, err: err}
}

func decode(t *testing.T, rec *httpResult, status int, dest any) {
	t.Helper()
	if rec.err != nil {
		t.Fatalf("HTTP request failed: %v", rec.err)
	}
	if rec.code != status {
		t.Fatalf("HTTP %d, want %d: %s", rec.code, status, rec.body)
	}
	if dest != nil {
		if err := json.Unmarshal(rec.body, dest); err != nil {
			t.Fatal(err)
		}
	}
}

func checkError(t *testing.T, rec *httpResult, status int, code string) {
	t.Helper()
	var result struct{ Error struct{ Code string } }
	decode(t, rec, status, &result)
	if result.Error.Code != code {
		t.Fatalf("got error code %q, want %q", result.Error.Code, code)
	}
}

func concurrent(call func() *httpResult) []*httpResult {
	results := make([]*httpResult, 8)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := range results {
		wg.Go(func() {
			<-start
			results[i] = call()
		})
	}
	close(start)
	wg.Wait()
	return results
}

type slot struct {
	ID, RoomID string
	Start, End time.Time
}

func readSlots(t *testing.T, rec *httpResult) []slot {
	t.Helper()
	var result struct{ Slots []slot }
	decode(t, rec, 200, &result)
	if result.Slots == nil {
		t.Fatal("expected a slots array")
	}
	return result.Slots
}

func (f fixture) scheduleBody() string {
	return fmt.Sprintf(`{"roomId":%q,"daysOfWeek":[1,2,3,4,5,6,7],"startTime":"09:00","endTime":"10:00"}`, f.room)
}

type booking struct{ ID, SlotID, UserID, Status string }

func readBooking(t *testing.T, rec *httpResult, status int) booking {
	t.Helper()
	var result struct{ Booking booking }
	decode(t, rec, status, &result)
	if _, err := uuid.Parse(result.Booking.ID); err != nil {
		t.Fatalf("invalid booking id %q", result.Booking.ID)
	}
	return result.Booking
}
