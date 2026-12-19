## Remote Agents — comandos de desenvolvimento.
## `make help` lista os alvos.

COMPOSE := docker compose -f deploy/compose/docker-compose.yml --env-file deploy/compose/.env
WEB     := pnpm --dir web

.PHONY: help
help: ## Lista os alvos disponíveis
	@grep -E '^[a-zA-Z_-]+:.*?## ' $(MAKEFILE_LIST) | awk 'BEGIN {FS = ":.*?## "}; {printf "  %-16s %s\n", $$1, $$2}'

# ---------------------------------------------------------------- ambiente local

deploy/compose/.env:
	@umask 077; printf 'AGENT_TOKEN=%s\n' "$$(openssl rand -hex 32)" > $@
	@echo "Token dos agentes gerado em $@"

.PHONY: compose-up
compose-up: deploy/compose/.env ## Sobe Relay + sandboxes em containers (localhost:8080)
	$(COMPOSE) up -d --build

.PHONY: compose-down
compose-down: ## Para o ambiente em containers (mantém os volumes)
	$(COMPOSE) down

.PHONY: compose-logs
compose-logs: ## Acompanha os logs do Relay e das sandboxes
	$(COMPOSE) logs -f

.PHONY: web-dev
web-dev: ## Interface ligada ao Relay local (http://localhost:5173)
	$(WEB) dev

.PHONY: web-demo
web-demo: ## Interface com dados de demonstração, sem Relay
	$(WEB) dev:demo

# ---------------------------------------------------------------- validação

.PHONY: go-check
go-check: ## Formatação, vet e testes do Go (com race detector)
	test -z "$$(gofmt -l cmd internal)" || (gofmt -l cmd internal; exit 1)
	go vet ./...
	go test -race -cover ./...

.PHONY: web-check
web-check: ## Lint, tipos, testes com cobertura e build do frontend
	$(WEB) lint
	$(WEB) typecheck
	$(WEB) test:coverage
	$(WEB) build

.PHONY: check
check: go-check web-check ## Toda a validação do projeto
