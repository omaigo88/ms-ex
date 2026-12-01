---
paths:
  - "*/pkg/**/*.go"
  - "*/internal/**/*.go"
  - "*/cmd/**/*.go"
---

# Layering

Dependency direction is strictly `cmd → internal/app → pkg/{api,kafka} → pkg/service → pkg/{domain,repository}`.

- **`pkg/api`** (HTTP handler / gRPC server) — converts wire types (ogen / proto)
  to service inputs and back, and maps service/domain errors to status codes in
  one place (`switch` with `errors.Is`). No business decisions here.
  - Order HTTP: not found → 404, status conflicts / out of stock → 409,
    validation → 400 (mostly done by ogen), everything else → 500.
  - Inventory gRPC: invalid UUID → `InvalidArgument`, not found → `NotFound`,
    invariant violations (`ErrInsufficientStock`, `ErrIncompatibleParts`,
    `ErrReservationUnderflow`) → `FailedPrecondition`, else `Internal`.
- **Authentication edge** lives in `pkg/api` too: Order's `AuthMiddleware`
  (HTTP) and Inventory's `AuthInterceptor` (gRPC) call IAM `Whoami` and put
  the session/user on `ctx` via `shared/pkg/auth`. Services read the user with
  `auth.UserUUIDFromContext` in the handler and pass it explicitly into
  service inputs — `pkg/service` never calls IAM. Order's outgoing calls to
  Inventory forward the session via `auth.UnaryClientInterceptor()` (wired in
  `internal/app`). A new RPC that must work without a user session (system
  calls, e.g. from Kafka) needs an explicit entry in the interceptor's allowlist.
- **Rate limiting** is an edge concern too: Order's `RateLimitMiddleware`
  (`pkg/api`) runs before auth with a consumer-owned `RateLimiter` interface;
  the GCRA implementation lives in `shared/pkg/ratelimit`. Business logic never
  sees it.
- **`pkg/kafka`** — the async equivalent of `pkg/api`: decode the event, call the
  service, return its error. No business logic.
- **`pkg/service`** — business rules and orchestration. Declares the interfaces
  it needs (`Repository`, `InventoryClient`, `TrManager`, publishers). Must not
  import ogen/HTTP types or Kafka/sarama. Proto *client* types are allowed only
  through those interfaces.
- **`pkg/domain`** (inventory) — aggregates guard their own invariants
  (`Part.Reserve/Release/Commit`); state changes only through methods, fields unexported.
- **`pkg/repository`** — persistence only; returns `ErrNotFound`, never HTTP/gRPC errors.
  Every repository has a Postgres and an in-memory implementation with the same behavior.
- **`internal/app`** — the only place that reads env vars, opens pools/connections,
  and builds concrete types. Owns close order (reverse of construction).

When adding a dependency to a service: add a method to the consumer-owned
interface, implement it, wire it in `internal/app`, regenerate mocks.
