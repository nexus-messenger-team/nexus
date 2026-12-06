#!/bin/sh
set -eu

if [ "$#" -gt 1 ]; then
    echo 'Usage: smoke-health.sh [BASE_URL]' >&2
    exit 2
fi

base_url=${1:-${BASE_URL:-http://localhost:8080}}

for tool in curl jq; do
    if ! command -v "$tool" >/dev/null 2>&1; then
        echo "Missing required command: $tool" >&2
        exit 1
    fi
done

body=$(mktemp "${TMPDIR:-/tmp}/nexus-smoke.XXXXXX")
trap 'rm -f "$body"' EXIT
trap 'exit 1' HUP INT TERM

for endpoint in /livez /readyz; do
    case "$endpoint" in
        /livez) expected=ok ;;
        /readyz) expected=ready ;;
    esac

    if ! code=$(curl -q --silent --globoff --connect-timeout 2 --max-time 5 \
        --output "$body" --write-out '%{http_code}' \
        --url "${base_url%/}${endpoint}"); then
        echo "$endpoint: request failed (connection, timeout, or transfer error)" >&2
        exit 1
    fi

    if [ "$code" != 200 ]; then
        echo "$endpoint: expected HTTP 200, got $code" >&2
        exit 1
    fi

    if ! jq -es --arg expected "$expected" 'length == 1 and (.[0] | type == "object" and .status == $expected)' \
        "$body" >/dev/null 2>&1; then
        echo "$endpoint: expected a single JSON object with status=$expected" >&2
        exit 1
    fi

    echo "$endpoint: OK"
done
