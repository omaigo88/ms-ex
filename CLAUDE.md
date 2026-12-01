# ms-ex — "order a spaceship" microservices

Go 1.26 workspace of five services plus a shared module. Read
`docs/architecture.md` for diagrams; this file is the working contract.

## Services

| Module      | Transport                 | Owns                                   |
|-------------|---------------------------|----------------------------------------|
| `order`     | HTTP via Nginx `:8080` (ogen), 3 replicas | orders (Postgres), the only public API; per-IP rate limit (GCRA, `redis-ratelimit`) |
| `inventory` | gRPC `:50051`             | parts catalog + stock (Postgres)       |
| `payment`   | gRPC `:50052`             | payments (stateless)                   |
| `assembly`  | Kafka only (no port)      | simulated ship assembly (stateless)    |
| `iam`       | gRPC `:50053`             | users (Postgres, bcrypt) + sessions (Redis, 24 h TTL) |
| `shared`    | —                         | proto/OpenAPI contracts, generated code, `pkg/kafka`, `pkg/auth`, `pkg/ratelimit`, telemetry (`pkg/logger`, `pkg/metrics`, `pkg/tracing`) |

Order flow: `POST /orders` (Inventory `ReserveParts`) → `POST /orders/{id}/pay`
(Payment `PayOrder`, status `PAID`, publish `OrderPaid`) → AssemblyService
(5–15 s) publishes `ShipAssembled` → Order calls Inventory `CommitParts` →
status `ASSEMBLED`. Cancel only from `PENDING_PAYMENT` (Inventory `ReleaseParts`).

Auth (session-based): client calls IAM `Register`/`Login` → `session_uuid` →
sends `Authorization: Bearer <session_uuid>`. Order's HTTP middleware and
Inventory's gRPC interceptor call IAM `Whoami` on every request (no caching);
Order forwards the session to Inventory as outgoing metadata `session-uuid`;
an order's `user_uuid` comes from the session. Missing/invalid session → HTTP
401 / gRPC `Unauthenticated`. Inventory `CommitParts` is exempt (Kafka path).

Edge: Nginx (:8080) balances round-robin over 3 Order replicas. Each replica
checks every request (before auth) against one GCRA budget per client IP in
`redis-ratelimit` (`RATE_LIMIT_RPS`/`RATE_LIMIT_BURST`, default 50/50) — the
limit is shared, not ×3. Over the limit → 429 + `Retry-After`; Redis down →
fail open.

Observability: every service exports OTLP (logs + traces; Order also
business metrics) to the OTel Collector → Elasticsearch `otel-logs`/Kibana,
Prometheus/Grafana, Jaeger. The create-order flow (order, iam, inventory,
payment) is traced end to end via `otelhttp`/`otelgrpc`.

Statuses: `PENDING_PAYMENT`, `PAID`, `ASSEMBLED`, `CANCELLED`. Pay/Cancel on a
non-pending order → `ErrOrderAlreadyPaid` / `ErrOrderCancelled` /
`ErrOrderAssembled` → HTTP 409, state unchanged.

## Layout (every service)

```
<svc>/cmd/main.go            entrypoint: config, signals, graceful shutdown
<svc>/internal/app/          dependency wiring (container) — the only place that builds concrete types
<svc>/pkg/api/               transport adapter: wire ⇄ domain types, error → status code
<svc>/pkg/service/           business logic; depends only on interfaces it declares itself
<svc>/pkg/repository/        Postgres + in-memory implementations
<svc>/pkg/domain/            (inventory) aggregates with invariants
<svc>/pkg/kafka/             (order, assembly) Kafka adapters around the service
<svc>/migrations/            goose SQL migrations
```

## Commands (go-task; never call tools directly when a task exists)

| Task | What |
|------|------|
| `task setup` | install all pinned tools into `./bin` |
| `task gen` / `proto:gen` / `ogen:gen` / `mocks:gen` | regenerate code |
| `task format` | gofumpt + gci |
| `task lint` | golangci-lint v2 over all modules |
| `task test` | unit tests, `-race`, all modules |
| `task test:api` | `order/tests` — HTTP API against in-memory wiring, no Docker |
| `task test:coverage` | coverage, threshold 40% |
| `task up` / `stop` / `down` | core stack via `deploy/compose/docker-compose.yaml` (project `ms-ex`), telemetry export off |
| `task up-all` | core + `observability` profile (collector, ES/Kibana, Prometheus/Grafana, Jaeger) |
| `task migrate:{order,inventory,iam}:{up,down,status}` | goose |
| `task load:http` | vegeta through Nginx (`RATE`=200/s, `DURATION`=60s): shared limit (200 vs 429) and round-robin |
| `task test:e2e` | `scripts/e2e_test.sh`: `up-all` stack, Kafka chain, telemetry checks; tears down after |
| `task run:{order,inventory,payment,assembly,iam}` | run one service on the host |

Kafka UI: http://localhost:8090. Host Kafka listener: `localhost:9094`.
With `up-all`: Kibana :5601, Grafana :3000, Jaeger :16686, Prometheus :9090,
OTLP :4317.

## Definition of done

1. Generated code regenerated if contracts changed (`task gen`, `task mocks:gen`).
2. `task format`, `task lint` → 0 issues.
3. `task test` and `task test:api` pass.
4. Changes to infra, migrations, Kafka or cross-service flow → `task test:e2e` passes.
5. `go mod tidy -diff` is empty in every touched module.
6. **Architectural change → `docs/architecture.md` updated in the same change**
   (services, inter-service calls, Kafka events, statuses, persistence/locking,
   deployment, error contract, known limitations). See `.claude/rules/architecture-docs.md`.

Report results faithfully — if a step was skipped or failed, say so.

CI (`.github/workflows/ci.yml`) enforces steps 1–3 and 5 plus `task build`,
`task proto:lint` and `task test:coverage` on every PR. It does **not** run
e2e — step 4 is on you before opening the PR.

## Hard rules

- **Never hand-edit generated code**: `shared/pkg/proto/**`, `shared/pkg/openapi/**`,
  `**/mocks/**`. Change the source (`.proto`, OpenAPI YAML, interface) and regenerate.
- **Never edit an applied migration** — add a new one.
- Everything in the repo (code, comments, docs, commit messages) is in **English**.
- Commit/push only when explicitly asked. Never force-push without being asked.
- **`main` is protected** (ruleset `.github/rulesets/main.json`): no direct
  pushes. Work on a branch (`feat/…`, `fix/…`, `chore/…`, `docs/…`), push it, and
  open a PR; it merges only after the `CI passed` check is green and one approval.
- Keep the e2e script working: every behavior change that's visible via the API gets a scenario.
- Keep `docs/architecture.md` true: never finish an architectural change without updating it.

## Where the details live

- `.claude/rules/` — conventions, auto-loaded by path (Go style, layering,
  testing, persistence, Kafka, contracts, infra, observability); `architecture-docs.md` is
  always loaded.
- `.claude/skills/` — step-by-step playbooks: `verify`, `add-grpc-method`,
  `add-kafka-event`, `add-migration`, `change-order-api`, `add-service`.

## Known limitations (intentional, don't "fix" silently)

- No transactional outbox: `OrderPaid` is published after the DB commit; a
  publish failure is logged only.
- No cross-service saga/compensation.
- Order holds a row lock across gRPC calls in Pay/Cancel/MarkAssembled.
- No service-to-service auth: Inventory `CommitParts` skips the session check.
- Authentication only — no roles/ownership checks; no Whoami caching, no
  refresh tokens, fixed session TTL (all by design for this stage).
- Traces stop at Kafka (no context in message headers); Assembly exports logs only.
- Rate limit is per client IP only and fails open when `redis-ratelimit` is down.
