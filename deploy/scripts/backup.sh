#!/bin/sh
set -eu

backup_root=${1:-}
if [ -z "$backup_root" ]; then
  echo "usage: deploy/scripts/backup.sh /absolute/backup/directory" >&2
  exit 2
fi
case "$backup_root" in /*) ;; *) echo "backup directory must be absolute" >&2; exit 2;; esac
mkdir -p "$backup_root"
stamp=$(date -u +%Y%m%dT%H%M%SZ)
docker compose exec -T postgres pg_dump -U orbit -d orbit --format=custom > "$backup_root/orbit-$stamp.pgdump"
docker compose cp minio:/data "$backup_root/minio-$stamp"
echo "backup complete: $backup_root (database + MinIO objects)"
