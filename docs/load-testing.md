# Load testing the available slots endpoint

This test measures `GET /rooms/{roomId}/slots/list?date=…` under a fixed load. Before the measurement starts, the client obtains a JWT through `/dummyLogin` and requests the list once to warm the Redis cache. Use the demo Compose configuration. If you run the API process directly, this test requires `BOOKING_AUTH_MODE=demo`.

## Benchmark with Kafka and ClickHouse

On December 9, 2026, an Apple M4 Pro ran both Go services, the delivery process, PostgreSQL 16.13, Redis 7.4.2, Kafka 4.4.0, and ClickHouse 26.8.59.11. The k6 1.4.2 client sent HTTP requests over loopback to the API built with Go 1.27.1. The requests read cached data for December 10, with 18 available slots in one room.

| Request rate | Duration | List requests | Errors | p50 | p95 | p99 |
| --- | --- | ---: | ---: | ---: | ---: | ---: |
| 100/s | 15 s | 1500 | 0 | 1.06 ms | 1.88 ms | 2.75 ms |

The run had 0 dropped iterations. This scenario measures slot reads. The delay between saving a booking and seeing it in the report is measured separately from the response time of this endpoint.

## Baseline before adding Kafka

The baseline ran locally on December 9, 2026, on an Apple M4 Pro with Go 1.27.1, PostgreSQL 16.13, Redis 7.4.2, and k6 1.4.2. The database and cache used Unix sockets. The client sent HTTP requests to the compiled API over loopback. The dataset consisted of one test room with 18 available slots on December 10.

| Request rate | Duration | List requests | Errors | p50 | p95 | p99 |
| --- | --- | ---: | ---: | ---: | ---: | ---: |
| 100/s | 15 s | 1501 | 0 | 0.923 ms | 2.05 ms | 6.89 ms |

The run had 0 dropped iterations. The table includes only traffic to the endpoint under test. The results describe a single cached date in a small dataset. Assessing 99.9% availability requires a longer run against the full booking history.

## Reproducing the test

Run `make seed`, install k6, and choose a future weekday for the Atlas room.

```sh
DAY=2030-07-01 k6 run --summary-trend-stats 'avg,min,med,max,p(95),p(99)' load/k6_slots_list.js
```

The current Compose configuration requires k6 to trust `secrets/tls/ca.crt`. On Linux, set `SSL_CERT_FILE="$PWD/secrets/tls/ca.crt"` in the k6 process environment. By default, the test uses `https://localhost:8080` and the room created by `make seed`. Set `URL` and `ROOM` to use a different server and room. The script checks that p99 latency stays below 200 ms, the HTTP error rate does not exceed 0.1%, and no iterations are dropped.
