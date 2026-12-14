# Monitoring the stack

The `monitoring` Compose profile includes Prometheus and Grafana. Prometheus scrapes metrics from booking, analytics, and notifications every 15 seconds and retains seven days of history in the `prometheus_data` volume. For booking and analytics, Prometheus uses HTTPS and verifies the hostname and certificate chain against the local CA. Each scrape of booking and notifications reads queue state from PostgreSQL. Grafana stores its settings in the `grafana_data` volume. The dashboard and data source configurations come from the repository.

## Getting started

Run these commands from the project root.

```sh
make up
sh docker/monitoring/init-password.sh
docker compose --profile monitoring up -d grafana
```

Open the [booking service dashboard](http://127.0.0.1:3000/d/room-booking). For the first sign-in, use the username `admin` and the password in `secrets/monitoring/grafana-admin`. The script generates a random password once and stores it in a directory accessible only to its owner. Git and the Docker build context exclude the file. Grafana uses this secret when initializing a new database. For an existing database, change the password in Grafana.

Grafana is accessible from the host over loopback. Prometheus has no published port. Communication within the Compose network uses HTTP. To connect from another computer, use an SSH tunnel to the host or an HTTPS proxy with access controls. Keep metrics and administrative interfaces off the public internet.

## Reading the dashboard

- The availability chart shows `up` for each service. A value of zero means the scrape failed.
- The outbox event count and the age of the oldest event include events for which the relay has yet to record a Kafka acknowledgment. Both values are zero for an empty queue.
- The p95 report update latency measures the time from the Kafka record timestamp to a successful write to ClickHouse. There are no new observations while analytics is down. Check this chart alongside the `up` and outbox charts.
- The email charts show pending messages, expired messages still on record, and the number of retries over five minutes. The HTTP chart shows p95 latency for completed requests by route. If there are no requests during the selected interval, p95 is undefined.
- The video meeting queue request rate includes every attempt to claim a job, including attempts that find no jobs or return an error. Use this chart to compare the load across polling modes.

You can check the configuration and metric collection from the Prometheus container.

```sh
docker compose exec -T prometheus promtool check config /etc/prometheus/prometheus.yml
docker compose exec -T prometheus promtool query instant http://localhost:9090 up
```

After the first two scrapes, expect three time series with a value of 1. To test recovery in a dedicated test environment, stop `outbox-relay`, create a booking in the web interface, and wait for two scrapes. The `booking` queue charts will show one pending event and its increasing age. After you restart `outbox-relay`, both metrics should return to zero.

To stop collecting metrics without losing history, run `docker compose --profile monitoring stop grafana prometheus`.

## Verification on December 11, 2026

In an isolated environment running Prometheus 3.13.7 and Grafana 13.4.0, all three targets reported `up=1`. Each of the nine dashboard queries returned time series. Accessing the dashboard without signing in prompted for authentication. On the host, Grafana listened only on `127.0.0.1:3000`.

The `booking` queue was empty before the relay stopped. After it stopped, an employee created one booking in the web interface. Two consecutive scrapes showed one event aged 12.904 and 27.904 seconds, respectively. After the relay restarted, the next scrape showed zero events and an age of 0 seconds. The 15-second scrape interval determines the time resolution of this observation.

## Metrics and end-to-end measurements

In the demo environment, `GET /metrics` is available over HTTPS on ports 8080 and 8081 and over HTTP on port 8084.

| Service and port | What the metrics show |
| --- | --- |
| booking, 8080 | `room_booking_outbox_pending_events` and `room_booking_outbox_oldest_age_seconds` show the event count and the age of the oldest event for each of the booking, closure, and availability queues. An event counts as pending until publication is acknowledged. |
| analytics, 8081 | The `room_booking_report_projection_age_seconds` histogram measures the time from the Kafka timestamp to confirmation of the ClickHouse write. Reading the same event again adds another observation. The clocks must be synchronized to compare timestamps. |
| notifications, 8084 | `room_booking_mail_pending` and `room_booking_mail_expired` count pending messages and expired messages still on record by notification type. `room_booking_smtp_retries_total` counts delivery attempts that start after a job is reclaimed, including recovered leases. The counter resets when the process restarts. |

Booking and analytics also expose HTTP request counters and duration histograms. In a benchmark run before registration, search, and video conferencing were added, the available slots endpoint handled 100 requests per second for 15 seconds on a local stack with Kafka and ClickHouse. All 1500 requests succeeded, with a p99 latency of 2.75 ms. [Benchmark setup and k6 command](load-testing.md).

You can measure the delay between confirmation of an operation and the arrival of an email in Mailpit or an update to the daily report. Run the test with all services running or stop and restart the consumers during the test.
