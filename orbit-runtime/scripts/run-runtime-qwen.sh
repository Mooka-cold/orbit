#!/bin/zsh
set -euo pipefail

: "${QWEN_BASE_URL:?Set QWEN_BASE_URL to your Qwen OpenAI-compatible endpoint}"
export QWEN_BASE_URL
export QWEN_MODEL="${QWEN_MODEL:-qwen3.8-max}"
if ! security find-generic-password -a "$USER" -s orbit-credential-master-key -w >/dev/null 2>&1; then
  orbit_generated_master_key="$(openssl rand -base64 32)"
  security add-generic-password -U -a "$USER" -s orbit-credential-master-key -w "$orbit_generated_master_key" >/dev/null
  unset orbit_generated_master_key
fi
export ORBIT_CREDENTIAL_MASTER_KEY="$(security find-generic-password -a "$USER" -s orbit-credential-master-key -w)"
export ORBIT_BOOTSTRAP_QWEN_API_KEY="$(security find-generic-password -a "$USER" -s orbit-qwen-api-key -w)"
export GOCACHE="/tmp/orbit-go-cache"

orbit_runtime_addr="${ORBIT_ADDR:-127.0.0.1:8080}"
orbit_task_data_dir="${ORBIT_TASK_DATA_DIR:-./data/tasks}"
orbit_workspace_dir="${ORBIT_WORKSPACE_DIR:-./data/workspaces}"
orbit_enterprise_data_dir="${ORBIT_ENTERPRISE_DATA_DIR:-./data/enterprise}"

exec go run ./cmd/runtime-server \
  --addr "$orbit_runtime_addr" \
  --data-dir "$orbit_task_data_dir" \
  --work-dir "$orbit_workspace_dir" \
  --enterprise-data-dir "$orbit_enterprise_data_dir"
