---
paths:
  - "deploy/**"
  - "**/Dockerfile"
  - "Taskfile.yaml"
  - "go.work"
  - "**/go.mod"
  - "scripts/**"
  - ".github/**"
---

# Infrastructure and tooling

- One compose file, `deploy/compose/docker-compose.yaml`, project name `ms-ex`.
  Containers are `ms-ex-<service>-1` (the e2e script relies on these names).
  Use `task up` / `stop` / `down`; don't add parallel compose files.
- Services that need Kafka `depends_on: kafka-init: service_completed_successfully`;
  services that need Postgres depend on its healthcheck.
- **One Dockerfile for all services**: `deploy/docker/Dockerfile`, built from
  the repo root in workspace mode; compose picks the service with
  `target: <svc>`. Its single `builder` stage copies the repo and builds all
  binaries, so parallel compose builds share one stage instead of five
  concurrent full downloads (which on a cold cache sat silent for many
  minutes and looked hung). `go build` fetches modules into BuildKit cache
  mounts (`/go/pkg/mod`, `/root/.cache/go-build`) shared by all builds, so
  only the first build on a machine is slow. Don't add a `go mod download`
  step over just the go.mod files: with no sources it resolves no packages
  and downloads next to nothing. Never go back to per-service Dockerfiles.
  Runtime stage: alpine, non-root `appuser`. `.dockerignore` keeps the
  context to Go sources (no `bin/`, `.git`, tests, mocks, compose config); a
  file a binary needs at build time must not be ignored there.
- Tool versions are pinned in `Taskfile.yaml` vars and installed into `./bin`
  (`task setup`); never use globally installed linters/generators.
- Modules are listed in several places that must stay in sync: `go.work`,
  Taskfile `MODULES` var and the `for mod in …` loops (build, lint, test,
  test:coverage, coverage merge), `deploy/docker/Dockerfile` (build loop and
  a target), `.mockery.yaml`.
- After dependency changes run `go mod tidy` in each touched module
  (`GOWORK=off go mod tidy -diff` must be empty); gopls reports untidy modules
  even when the workspace builds. `go work sync` can drop `go.sum` lines, so
  always re-run tidy (and `-diff`) **after** `go work sync`, never before only.
- When adding a dependency to one module, pin shared transitive deps (pgx,
  `golang.org/x/*`) to the versions the other modules already use — the
  workspace build list otherwise silently upgrades every module.
- CI (`.github/workflows/ci.yml`) calls the same `task` targets as local runs —
  add new checks as tasks first, then call them from CI; never duplicate
  commands inline. Jobs: `lint` (build, golangci-lint, proto lint, format
  diff), `generated` (gen + mocks diff, `go mod tidy -diff`), `unit-tests`
  (`test:coverage`), `api-tests`. The `CI passed` job aggregates them and is
  the only required check in the ruleset — add a new job to its `needs`, don't
  rename it. A new module also goes into the tidy loop there.
- Order runs as `deploy.replicas: 3` behind `nginx` (config
  `deploy/compose/nginx/nginx.conf`, host :8080); replicas have no host port,
  containers are `ms-ex-order-1..3`. Nginx must keep overwriting `X-Real-IP`
  (the rate-limit key) and keep `resolver 127.0.0.11` + `server … resolve`
  so recreated replicas are found. Scripts reach Order only via :8080 and
  wait for all replicas (a 502 from Nginx means one isn't up yet).
- Ports: Nginx→Order 8080, redis-ratelimit 6380, Inventory 50051, Payment 50052, IAM 50053,
  order-postgres 5432, inventory-postgres 5433, iam-postgres 5434, Redis 6379,
  Kafka 9094 (host) / 9092 (in-network), Kafka UI 8090; observability profile:
  OTLP 4317/4318, Elasticsearch 9200, Kibana 5601, Prometheus 9090,
  Grafana 3000, Jaeger 16686.
- Observability backends are the Compose profile `observability`
  (`task up-all`); configs live in `deploy/compose/observability/`. `task up`
  exports `OTEL_SDK_DISABLED=true`, `up-all` `false`; `stop`/`down` always pass
  `--profile observability`. App services depend on `otel-collector` with
  `required: false` (needs Compose ≥ 2.20) — never a hard dependency on a
  profiled service. Every app service gets `OTEL_EXPORTER_OTLP_ENDPOINT` and
  `OTEL_SDK_DISABLED` in compose.
- Compose env files: `order.env`, `inventory.env`, `iam.env` (all passed by
  `task up/stop/down`); variables are service-prefixed so they can't collide.
