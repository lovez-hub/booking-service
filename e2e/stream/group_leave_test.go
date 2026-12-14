//go:build stream

package stream_test

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/twmb/franz-go/pkg/kerr"
	"github.com/twmb/franz-go/pkg/kgo"
	"github.com/twmb/franz-go/pkg/kmsg"

	"room-booking/internal/bookingstream"
	"room-booking/internal/events"
)

func TestConsumerLeavesGroupOnShutdown(t *testing.T) {
	seeds := os.Getenv("TEST_KAFKA_BROKERS")
	if seeds == "" {
		t.Skip("set TEST_KAFKA_BROKERS to verify graceful consumer shutdown")
	}
	brokers := strings.Split(seeds, ",")
	inspector, err := kgo.NewClient(kgo.SeedBrokers(brokers...))
	if err != nil {
		t.Fatal(err)
	}
	defer inspector.Close()
	group := "stream-leave-" + uuid.NewString()
	describe := func() kmsg.DescribeGroupsResponseGroup {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		request := kmsg.NewPtrDescribeGroupsRequest()
		request.Groups = []string{group}
		reply, err := request.RequestWith(ctx, inspector)
		if err != nil {
			t.Fatal(err)
		}
		if len(reply.Groups) != 1 || reply.Groups[0].Group != group {
			t.Fatalf("unexpected DescribeGroups response for %s", group)
		}
		g := reply.Groups[0]
		if err := kerr.ErrorForCode(g.ErrorCode); err != nil && !errors.Is(err, kerr.GroupIDNotFound) {
			t.Fatal(err)
		}
		return g
	}

	ctx, stop := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		bookingstream.Run(ctx, brokers, events.DefaultTopic, group, func(context.Context, []events.BookingState) error { return nil }, nil)
	}()
	defer stop()
	eventually(t, "test consumer joined Kafka", func() bool {
		g := describe()
		return g.State == "Stable" && len(g.Members) == 1
	})
	stop()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("consumer did not shut down")
	}
	// A graceful leave removes the member before Run returns. Waiting for the
	// session timeout here would hide a dropped LeaveGroup request.
	if g := describe(); len(g.Members) != 0 {
		t.Fatalf("Kafka still lists %d members after shutdown (%s)", len(g.Members), g.State)
	}
}
