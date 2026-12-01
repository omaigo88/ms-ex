#!/bin/bash
#
# HTTP load test against the running stack (`task up-all` or `task up`):
# logs in a user through IAM, creates an order, then hammers
# GET /api/v1/orders/{uuid} through Nginx with vegeta at RATE for DURATION.
#
# What to expect: the 3 OrderService replicas share one GCRA limit in
# redis-ratelimit, so the accepted requests are about
#   RATE_LIMIT_RPS · duration + RATE_LIMIT_BURST
# in total — not three times that — and the rest is 429. Responses are spread
# round-robin over the replicas (X-Upstream header set by Nginx).
#
# Usage: RATE=200 DURATION=60s scripts/load_http.sh   (also `task load:http`)

set -euo pipefail

REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
VEGETA="${VEGETA:-$REPO_ROOT/bin/vegeta}"
BASE_URL="${BASE_URL:-http://localhost:8080}"
RATE="${RATE:-200}"
DURATION="${DURATION:-60s}"
LIMIT_RPS="${RATE_LIMIT_RPS:-50}"
LIMIT_BURST="${RATE_LIMIT_BURST:-50}"
GRPCURL_IMAGE="fullstorydev/grpcurl:v1.9.3"

OUT_DIR="$(mktemp -d)"
trap 'rm -rf "$OUT_DIR"' EXIT

grpc() {
	docker run --rm --network ms-ex_default "$GRPCURL_IMAGE" -plaintext -d "$2" iam:50053 "$1"
}

echo "==> Logging in a load-test user"
LOGIN="load-$(date +%s)"
credentials="{\"login\":\"$LOGIN\",\"password\":\"load-password\"}"
grpc auth.v1.AuthService/Register "$credentials" >/dev/null
SESSION=$(grpc auth.v1.AuthService/Login "$credentials" | jq -r .sessionUuid)

echo "==> Creating an order to read"
order_body='{"hull_uuid":"550e8400-e29b-41d4-a716-446655440001","engine_uuid":"550e8400-e29b-41d4-a716-446655440003"}'
ORDER=$(curl -fsS -X POST "$BASE_URL/api/v1/orders" -H "Authorization: Bearer $SESSION" \
	-H 'Content-Type: application/json' -d "$order_body" | jq -r .order_uuid)

# Start from a full burst so the numbers below are predictable.
echo "==> Waiting for the rate-limit bucket to refill"
sleep 2

echo "==> Attacking GET /api/v1/orders/{uuid} at ${RATE}/s for ${DURATION} (limit ${LIMIT_RPS}/s, burst ${LIMIT_BURST})"
printf 'GET %s/api/v1/orders/%s\nAuthorization: Bearer %s\n' "$BASE_URL" "$ORDER" "$SESSION" |
	"$VEGETA" attack -rate="${RATE}/s" -duration="$DURATION" -timeout=10s >"$OUT_DIR/results.bin"

"$VEGETA" report "$OUT_DIR/results.bin"
"$VEGETA" encode -to json "$OUT_DIR/results.bin" >"$OUT_DIR/results.json"

total=$(wc -l <"$OUT_DIR/results.json" | tr -d ' ')
accepted=$(jq -s '[.[] | select(.code == 200)] | length' "$OUT_DIR/results.json")
limited=$(jq -s '[.[] | select(.code == 429)] | length' "$OUT_DIR/results.json")
seconds=$("$VEGETA" report -type=json "$OUT_DIR/results.bin" | jq '(.duration / 1e9) | ceil')
expected=$(awk -v r="$LIMIT_RPS" -v s="$seconds" -v b="$LIMIT_BURST" 'BEGIN { printf "%d", r * s + b }')

echo
echo "==> Shared limit check"
echo "requests: $total   200: $accepted   429: $limited   other: $((total - accepted - limited))"
echo "expected accepted with ONE shared limit:      ~$expected  (${LIMIT_RPS}/s x ${seconds}s + burst ${LIMIT_BURST})"
echo "would be accepted with a limit per replica:   ~$((expected * 3))"

echo
echo "==> Responses per replica (X-Upstream, round-robin)"
jq -r '.headers["X-Upstream"][0] // "none"' "$OUT_DIR/results.json" | sort | uniq -c
