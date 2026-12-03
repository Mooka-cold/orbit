.PHONY: setup doctor sandbox test run-api run-web run-codex compose-up compose-down compose-logs health backup import-json

setup:
	npm --prefix orbit-dsh-runtime install
	npm --prefix orbit-runtime-web install

doctor:
	npm --prefix orbit-dsh-runtime run doctor

sandbox:
	docker build -t orbit-agent-sandbox:latest orbit-runtime/sandbox

test:
	cd orbit-runtime && GOCACHE=/tmp/orbit-runtime-go-cache go test ./...
	npm --prefix orbit-runtime-web run build
	npm --prefix orbit-dsh-runtime run doctor
	npm --prefix orbit-runtime-web audit --omit=dev --audit-level=high

run-api:
	@test -f .env || (echo "Create .env from .env.example first"; exit 1)
	@set -a; . ./.env; set +a; cd orbit-runtime; exec go run ./cmd/runtime-server --addr :8080

run-web:
	npm --prefix orbit-runtime-web run dev

run-codex:
	@cd orbit-runtime; ORBIT_RUNTIME_INTERNAL_TOKEN="$${ORBIT_RUNTIME_INTERNAL_TOKEN:-orbit-local-runtime-token-change-me}" exec go run ./cmd/orbit-codex-runner --workspace ..

compose-up:
	@test -n "$$ORBIT_CREDENTIAL_MASTER_KEY" || (echo "Set ORBIT_CREDENTIAL_MASTER_KEY first"; exit 1)
	docker compose up -d --build

compose-down:
	docker compose down

compose-logs:
	docker compose logs -f api worker web

health:
	./deploy/scripts/healthcheck.sh

backup:
	@test -n "$$BACKUP_DIR" || (echo "Set BACKUP_DIR to an absolute path"; exit 1)
	./deploy/scripts/backup.sh "$$BACKUP_DIR"

import-json:
	@test -n "$$ORBIT_DATABASE_URL" || (echo "Set ORBIT_DATABASE_URL first"; exit 1)
	@test -n "$$ORBIT_CREDENTIAL_MASTER_KEY" || (echo "Set ORBIT_CREDENTIAL_MASTER_KEY first"; exit 1)
	cd orbit-runtime && go run ./cmd/orbit-import-json --data-dir ./data/enterprise
