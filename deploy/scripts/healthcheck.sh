#!/bin/sh
set -eu
docker compose ps
curl --fail --silent --show-error http://127.0.0.1:8080/api/health
curl --fail --silent --show-error http://127.0.0.1:3000/login >/dev/null
echo "Orbit API and Web are healthy"
