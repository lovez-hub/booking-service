//go:build conferencebench

package conference

import (
	"fmt"
	"os"
	"slices"
	"sync"
	"testing"
	"time"
)

// BenchmarkProvider measures calls to the external conference-mock process.
// Each booking ID is sent twice so both transports also exercise replay.
func BenchmarkProvider(b *testing.B) {
	endpoint := os.Getenv("BENCH_CONFERENCE_URL")
	if endpoint == "" {
		b.Fatal("set BENCH_CONFERENCE_URL to the running conference-mock")
	}
	for _, concurrency := range []int{1, 8} {
		b.Run(fmt.Sprintf("parallel-%d", concurrency), func(b *testing.B) {
			client, err := newProvider(endpoint)
			if err != nil {
				b.Fatal(err)
			}
			b.Cleanup(func() {
				if err := client.Close(); err != nil {
					b.Error(err)
				}
			})

			ids := make([]string, b.N)
			for i := range ids {
				ids[i] = fmt.Sprintf("00000000-0000-4000-8000-%012x", i/2)
			}
			// Establish the connections with the same level of concurrency as the timed run.
			warm := make([]string, concurrency*8)
			for i := range warm {
				warm[i] = "ffffffff-ffff-4fff-8fff-ffffffffffff"
			}
			call := func(batch []string, elapsed []time.Duration) {
				var workers sync.WaitGroup
				for worker := range min(concurrency, len(batch)) {
					workers.Go(func() {
						for i := worker; i < len(batch); i += concurrency {
							start := time.Now()
							link, err := client.meeting(b.Context(), batch[i])
							elapsed[i] = time.Since(start)
							if err != nil || link != "https://meet.example.test/meetings/"+batch[i] {
								b.Errorf("wrong provider result for %s: link=%q, err=%v", batch[i], link, err)
								return
							}
						}
					})
				}
				workers.Wait()
			}
			call(warm, make([]time.Duration, len(warm)))
			if b.Failed() {
				return
			}
			timings := make([]time.Duration, len(ids))
			b.ResetTimer()
			call(ids, timings)
			b.StopTimer()
			slices.Sort(timings)
			for _, percentile := range []int{50, 95, 99} {
				rank := (percentile*len(timings) + 99) / 100
				b.ReportMetric(float64(timings[rank-1])/float64(time.Microsecond), fmt.Sprintf("p%d-us", percentile))
			}
		})
	}
}
