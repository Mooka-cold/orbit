#!/bin/sh
set -eu
dump=${1:-}
confirmation=${2:-}
if [ ! -f "$dump" ] || [ "$confirmation" != "RESTORE-ORBIT" ]; then
  echo "usage: deploy/scripts/restore.sh /absolute/path/orbit.pgdump RESTORE-ORBIT" >&2
  echo "This overwrites database records. Restore MinIO from the matching backup separately." >&2
  exit 2
fi
docker compose exec -T postgres pg_restore -U orbit -d orbit --clean --if-exists < "$dump"
echo "database restore complete"
