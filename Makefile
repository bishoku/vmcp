.PHONY: verify core composite-pods web images
verify: core composite-pods web
composite-pods:
	scripts/test-composite-pods.sh
core:
	@test -n "$$VMCP_TEST_DATABASE_URL" || (echo 'Set VMCP_TEST_DATABASE_URL to a disposable PostgreSQL instance' >&2; exit 1)
	@test -n "$$VMCP_TEST_REDIS_URL" || (echo 'Set VMCP_TEST_REDIS_URL to a disposable Redis instance' >&2; exit 1)
	@test -f "$$VMCP_TEST_RESET_PLUGIN" || (echo 'Set VMCP_TEST_RESET_PLUGIN to the absolute path of the TinyGo test package' >&2; exit 1)
	cd core && go vet ./...
	cd core && VMCP_TEST_PLUGIN="$$VMCP_TEST_RESET_PLUGIN" VMCP_REQUIRE_INTEGRATION=1 VMCP_REQUIRE_SDK_INTEROP=1 go test -race -count=1 -json ./... > ../verification.jsonl
	python3 scripts/check-test-results.py verification.jsonl --require-composite
	rm -f verification.jsonl
web:
	cd web && npm run format:check && npm run test:format && npm test && npm run lint && npm run build && npm run validate:api && npm run test:browser
images:
	docker build --build-arg SERVICE=control-plane -t vmcp/control-plane:local core
	docker build --build-arg SERVICE=data-plane -t vmcp/data-plane:local core
	docker build --build-arg SERVICE=migrate -t vmcp/migrate:local core
	docker build --build-arg SERVICE=audit-exporter -t vmcp/audit-exporter:local core

	docker build --build-arg SERVICE=tenant-router -t vmcp/tenant-router:local core
