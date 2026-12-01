#!/bin/sh
# Installs the otel-logs index template. The template composes ES's built-in
# OTel component templates (logs@mappings, otel@mappings, …), which ES
# installs asynchronously a little after it reports healthy — until then the
# PUT fails with 400, so retry for up to two minutes.
set -u

for _ in $(seq 1 60); do
	if curl -fsS -X PUT http://elasticsearch:9200/_index_template/otel-logs \
		-H 'Content-Type: application/json' \
		--data-binary @/otel-logs-index-template.json; then
		echo
		echo "index template otel-logs installed"
		exit 0
	fi
	sleep 2
done

echo "gave up installing the otel-logs index template" >&2
exit 1
