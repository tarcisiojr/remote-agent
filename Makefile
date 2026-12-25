## Remote Agents — comandos de desenvolvimento.
## `make help` lista os alvos.

COMPOSE := docker compose -f deploy/compose/docker-compose.yml --env-file deploy/compose/.env
WEB     := pnpm --dir web

# Banco de testes de integração: o Postgres local, se deploy/compose/.env existir.
PG_PASSWORD       := $(shell grep '^PG_PASSWORD=' deploy/compose/.env 2>/dev/null | cut -d= -f2)
TEST_DATABASE_URL := $(if $(PG_PASSWORD),postgres://ra:$(PG_PASSWORD)@127.0.0.1:5432/remote_agents?sslmode=disable)

# Porta da interface no ambiente local: a variável WEB_PORT, ou a linha WEB_PORT=
# de deploy/compose/.env. O make up libera essa origem e o login volta para ela.
WEB_PORT ?= $(or $(shell grep '^WEB_PORT=' deploy/compose/.env 2>/dev/null | cut -d= -f2),5173)
export WEB_PORT

# Cobertura mínima do código Go de produção, em %. Só sobe.
GO_COVERAGE_MIN := 95

.PHONY: help
help: ## Lista os alvos disponíveis
	@grep -E '^[a-zA-Z_-]+:.*?## ' $(MAKEFILE_LIST) | awk 'BEGIN {FS = ":.*?## "}; {printf "  %-16s %s\n", $$1, $$2}'

# ---------------------------------------------------------------- ambiente local

.PHONY: env
env: ## Gera/completa os segredos locais em deploy/compose/.env
	@sh deploy/compose/env.sh deploy/compose/.env

.PHONY: up
up: env ## Sobe a plataforma e espera ela ficar pronta (API em localhost:8090; UI via make web-dev)
	$(COMPOSE) --profile build build sandbox-image agent-claude-image agent-opencode-image
	$(COMPOSE) up -d --build --remove-orphans --wait --wait-timeout 600

.PHONY: browser-image
browser-image: ## Constrói o navegador das sandboxes (docs/operations/navegador.md)
	docker build -t remote-agents/browser:dev -f deploy/images/browser.Dockerfile .

.PHONY: web-editor-image
web-editor-image: ## Constrói o editor no navegador (docs/operations/editor-no-navegador.md)
	docker build -t remote-agents/web-editor:dev -f deploy/images/web-editor.Dockerfile .

.PHONY: browser-test
browser-test: browser-image ## Testa o agentd com o navegador de verdade, sem rede e sem privilégios
	@sh scripts/browser-test.sh remote-agents/browser:dev

.PHONY: compose-up
compose-up: up ## O mesmo que make up

.PHONY: down
down: ## Para a plataforma (mantém volumes; sandboxes criadas continuam paradas)
	$(COMPOSE) down

.PHONY: logs
logs: ## Acompanha os logs dos serviços
	$(COMPOSE) logs -f

.PHONY: sandboxes-rm
sandboxes-rm: ## Remove todos os containers de sandbox criados pelo control plane
	docker ps -aq --filter label=remote-agents.sandbox --filter network=remote-agents-sandboxes | xargs -r docker rm -f
	docker ps -aq --filter label=remote-agents.web-editor --filter network=remote-agents-sandboxes | xargs -r docker rm -f

.PHONY: web-dev
web-dev: ## Interface ligada ao control plane local (http://localhost:5173, ou WEB_PORT)
	$(WEB) dev

.PHONY: web-demo
web-demo: ## Interface com dados de demonstração, sem backend
	$(WEB) dev:demo

# ---------------------------------------------------------------- backup (docs/operations/backup.md)

BACKUP_DIR ?= backups
backup_run = mkdir -p -m 700 "$(BACKUP_DIR)" && BACKUP_DIR="$(abspath $(BACKUP_DIR))" BACKUP_USER="$$(id -u):$$(id -g)" \
	BACKUP_IDENTITY="$(abspath $(IDENTITY))" $(BACKUP_COMPOSE) run --rm --build
BACKUP_COMPOSE = docker compose -f deploy/compose/docker-compose.yml -f scripts/backup/compose.yml --env-file deploy/compose/.env

.PHONY: backup
backup: ## Copia o banco e o cofre para backups/ (BACKUP_RECIPIENT=age1…)
	@$(backup_run) backup criar

.PHONY: backup-verify
backup-verify: ## Abre um pacote e confere, sem restaurar (FILE=… IDENTITY=chave privada)
	@test -f "$(FILE)" && test -f "$(IDENTITY)" || { echo "uso: make backup-verify FILE=pacote IDENTITY=chave"; exit 2; }
	@docker build -q -t remote-agents/backup:dev -f scripts/backup/Dockerfile . >/dev/null
	@docker run --rm --init --network none --read-only --cap-drop ALL --security-opt no-new-privileges --user "$$(id -u):$$(id -g)" \
	  -v "$(abspath $(FILE)):/pacote:ro" -v "$(abspath $(IDENTITY)):/chave:ro" remote-agents/backup:dev verificar /pacote

.PHONY: restore
restore: ## Restaura num ambiente vazio (FILE=… IDENTITY=chave privada ARGS=--substituir)
	@test -f "$(FILE)" && test -f "$(IDENTITY)" || { echo "uso: make restore FILE=pacote IDENTITY=chave"; exit 2; }
	@# Inventar uma AGENT_KEY aqui deixaria de fora as sandboxes e os webhooks.
	@grep -q '^AGENT_KEY=.' deploy/compose/.env 2>/dev/null || { echo "falta a AGENT_KEY original em deploy/compose/.env (docs/operations/backup.md)"; exit 2; }
	@sh deploy/compose/env.sh deploy/compose/.env
	@# Sem recriar: noutra cópia do código, estes seriam o banco e o cofre em uso.
	$(COMPOSE) up -d --no-recreate --wait postgres openbao
	@$(backup_run) -v "$(abspath $(FILE)):/pacote:ro" backup restaurar /pacote $(ARGS)

.PHONY: backup-sandboxes
backup-sandboxes: ## Compara as sandboxes do banco com as do Docker, depois de restaurar
	@docker ps -a --filter label=remote-agents.sandbox --filter network=remote-agents-sandboxes --format '{{.Label "remote-agents.sandbox"}}' \
	  | { $(backup_run) -T backup sandboxes; }

# ---------------------------------------------------------------- validação

.PHONY: go-check
go-check: ## Formatação, vet e testes do Go (com race detector)
	test -z "$$(gofmt -l cmd internal)" || (gofmt -l cmd internal; exit 1)
	go vet ./...
	@# Com o Postgres local de pé (make up), os testes do pgstore rodam contra ele.
	mkdir -p coverage
	RA_TEST_DATABASE_URL="$(TEST_DATABASE_URL)" go test -race -covermode=atomic -coverpkg=./internal/... -coverprofile=coverage/go.out ./...
	@# Sem o Postgres, o pgstore fica sem teste: a cobertura só avisa.
	sh scripts/go-coverage.sh coverage/go.out $(GO_COVERAGE_MIN) $(if $(TEST_DATABASE_URL),,avisa)

.PHONY: flaky
flaky: ## Repete os testes em ordem sorteada e diz quais variam (SUITE=go|web|e2e ROUNDS=5 ARGS="-- ./internal/relay")
	@RA_TEST_DATABASE_URL="$(TEST_DATABASE_URL)" python3 scripts/flaky/repeat.py $(or $(SUITE),go) --rounds $(or $(ROUNDS),5) $(ARGS)

.PHONY: e2e
e2e: ## Sobe uma plataforma descartável, roda os cenários no navegador e apaga tudo (ARGS="-g anexa")
	pnpm --dir e2e install --frozen-lockfile
	test -d web/node_modules || $(WEB) install --frozen-lockfile
	pnpm --dir e2e typecheck
	@node e2e/run.ts $(ARGS)

.PHONY: backup-check
backup-check: ## Faz backup de uma plataforma descartável, restaura em outra e testa as falhas
	pnpm --dir e2e install --frozen-lockfile
	test -d web/node_modules || $(WEB) install --frozen-lockfile
	pnpm --dir e2e typecheck
	@node e2e/run.ts --config backup.config.ts

.PHONY: kube-check
kube-check: ## Instala o chart num cluster kind descartável e testa tudo
	helm lint deploy/helm/remote-agents -f deploy/k8s/test-values.yaml
	$(COMPOSE) --profile build build -q sandbox-image agent-claude-image agent-opencode-image relay egress controlplane
	docker build -q -t remote-agents/web:dev -f deploy/images/web.Dockerfile .
	docker build -q -t remote-agents/web-editor:dev -f deploy/images/web-editor.Dockerfile .
	sh deploy/k8s/test.sh

.PHONY: kube-standby-check
kube-standby-check: ## Derruba as réplicas ativas num cluster kind descartável e mede a parada (PART=controlplane ou relay)
	helm lint deploy/helm/remote-agents -f deploy/k8s/test-standby-values.yaml --set highAvailability.enabled=true
	$(COMPOSE) --profile build build -q sandbox-image agent-claude-image relay egress controlplane
	docker build -q -t remote-agents/web:dev -f deploy/images/web.Dockerfile .
	set -e; for part in $${PART:-controlplane relay}; do sh deploy/k8s/test-standby.sh "$$part"; done

.PHONY: kube-upgrade-check
kube-upgrade-check: ## Ensaia num cluster kind descartável a atualização da última versão publicada para este código
	helm lint deploy/helm/remote-agents -f deploy/k8s/test-upgrade-values.yaml
	$(COMPOSE) --profile build build -q sandbox-image agent-claude-image relay egress controlplane
	docker build -q -t remote-agents/web:dev -f deploy/images/web.Dockerfile .
	docker build -q -t remote-agents/dockerd:dev -f deploy/images/dockerd.Dockerfile .
	sh deploy/k8s/test-upgrade.sh

.PHONY: kube-signatures-check
kube-signatures-check: ## Prova num cluster kind descartável que ele só aceita imagens assinadas (imageSignatures)
	sh deploy/k8s/test-signatures.sh

.PHONY: chart-test
chart-test: ## Testa o que o chart gera e recusa, sem cluster
	python3 -m unittest discover -s deploy/k8s -p test_chart.py

.PHONY: openapi
openapi: ## Regrava docs/api/openapi.json a partir das rotas (o go-check confere)
	go test ./internal/controlplane/api -run '^TestEspecificacaoEmDia$$' -count=1 -update

.PHONY: migrations-check
migrations-check: ## Reprova mudança em migração do banco já presente na main (BASE=commit para comparar com outro)
	python3 -m unittest scripts/test_migrations_check.py
	sh scripts/migrations-check.sh "$(BASE)"

promtool = docker run --rm --network none -v "$(CURDIR)/deploy/observability:/regras:ro" -w /regras --entrypoint promtool $(call tool,prometheus)

.PHONY: observability-check
observability-check: ## Confere e testa as regras de alerta com o promtool
	$(promtool) check rules alertas.yml
	$(promtool) test rules alertas_test.yml

.PHONY: vm-check
vm-check: ## Testa os scripts da VM de teste (com comandos simulados)
	sh deploy/vm/test.sh

.PHONY: web-check
web-check: ## Lint, tipos, testes com cobertura e build do frontend
	$(WEB) lint
	$(WEB) typecheck
	$(WEB) test:coverage
	$(WEB) build

# ---------------------------------------------------------------- versões

tool = $$(sh scripts/release/tool.sh $(1))

.PHONY: workflows-check
workflows-check: ## Erros e falhas de segurança nos workflows do GitHub
	docker run --rm -v "$(CURDIR)/.github:/repo/.github:ro" -v "$(CURDIR)/.git:/repo/.git:ro" -w /repo $(call tool,actionlint)
	docker run --rm -v "$(CURDIR)/.github:/repo/.github:ro" -w /repo $(call tool,zizmor) --offline --strict-collection .

.PHONY: deps-check
deps-check: ## Vulnerabilidades com correção nas dependências do Go e da web
	sh scripts/release/scan.sh repo

.PHONY: release-test
release-test: ## Testa as regras de versão, changelog e publicação, e a leitura dos testes repetidos
	python3 -m unittest discover -s scripts/release
	python3 -m unittest discover -s scripts/flaky

# Arquiteturas do ensaio. A que não for a da máquina precisa de emulação (QEMU).
RELEASE_ARCHS ?= $(shell docker version -f '{{.Server.Arch}}' 2>/dev/null)
RELEASE_DIR   := $(CURDIR)/.release

.PHONY: release-check
release-check: ## Ensaia uma versão em .release/: constrói, varre e testa num registry descartável
	@set -e; check="$$(python3 scripts/release/release.py check)"; \
	version="$$(echo "$$check" | sed -n 's/^version=//p')"; \
	for arch in $(RELEASE_ARCHS); do sh scripts/release/build.sh $$arch "$$version" "$(RELEASE_DIR)/built"; done; \
	sh scripts/release/scan.sh layout "$(RELEASE_DIR)"/built/*; \
	python3 scripts/release/release.py assemble "$$version" ghcr.io/acme "$(RELEASE_DIR)/built" "$(RELEASE_DIR)/release" \
	  $(addprefix --arch ,$(RELEASE_ARCHS)) --source https://github.com/acme/remote-agent; \
	sh scripts/release/prove.sh "$(RELEASE_DIR)/release" "$$version"

.PHONY: check
check: go-check web-check ## Toda a validação do projeto
