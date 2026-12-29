# Dashboards

Grafana dashboards for Docket. They are kept in the repository but are not
part of the release image.

## Grafana dashboards

| File | Shows |
|---|---|
| `grafana/docket-delivery.json` | Per team: sprint burndown against an ideal line from the sprint's own dates, scope and ticket count committed vs completed, cumulative flow by column, backlog size, blocked and open tickets, velocity per sprint |
| `grafana/docket-service.json` | Requests by status, error rate, latency percentiles, busiest and slowest routes, traffic per instance, restarts, and the Go runtime: goroutines, memory, GC |

Import them in Grafana (Dashboards → New → Import), or provision the
directory. Each dashboard asks for a Prometheus data source and filters by
`job`. Delivery also filters by org, team and sprint; Service also filters by
`instance`. A dropdown in each dashboard links to the other.

## What to scrape

The two dashboards read from two different endpoints:

| Dashboard | Endpoint | Auth |
|---|---|---|
| Service | `/metrics` on `METRICS_PORT` (9412) | None, so keep the port private: see [Kubernetes](../README.md#kubernetes) |
| Delivery | `/api/v1/metrics` on the app port | Bearer API token with the `metrics:read` scope |

Scrape `/metrics` on every replica, not through a Service. Otherwise Service
shows one instance instead of all of them. `/api/v1/metrics` returns the same
numbers from every replica (they come from the database), so scrape it once,
through the Service. Each API token belongs to one org, so you need one token,
and one scrape job, per org.

```yaml
scrape_configs:
  - job_name: docket-business
    metrics_path: /api/v1/metrics
    authorization:
      credentials_file: /etc/prometheus/docket-token
    static_configs:
      - targets: ["docket.docket.svc:80"]
```

The sprint panels stay empty until a sprint with start and end dates is active.
`/api/v1/metrics` reports the active sprint plus any closed in the last seven
days, so velocity only goes further back if you keep the series with a
recording rule.
