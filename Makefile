.PHONY: css test lint vuln e2e e2e-up e2e-down e2e-coverage

css:
	npx @tailwindcss/cli -i static/css/input.css -o static/css/styles.css --minify

test:
	go test ./...

lint:
	@if command -v golangci-lint >/dev/null; then golangci-lint run; \
	else echo "golangci-lint not installed, skipping"; fi

vuln:
	@if command -v govulncheck >/dev/null; then govulncheck ./...; \
	else echo "govulncheck not installed (go install golang.org/x/vuln/cmd/govulncheck@latest), skipping"; fi

e2e: e2e-up
	cd e2e && npx playwright test; \
	status=$$?; \
	cd .. && $(MAKE) e2e-coverage; \
	$(MAKE) e2e-down; \
	exit $$status

e2e-up:
	mkdir -p coverage
	# The app runs as non-root (distroless nonroot, uid 65532) and must be able to write coverage data.
	chmod 777 coverage
	docker compose -f docker-compose.test.yml up -d --build --wait --wait-timeout 300
	docker compose -f docker-compose.test.yml exec -T postgres \
		psql -U deckel -d deckel_test -f /seed.sql

e2e-down:
	docker compose -f docker-compose.test.yml down -v
	rm -rf coverage

e2e-coverage:
	docker compose -f docker-compose.test.yml stop app
	go tool covdata textfmt -i=./coverage -o=coverage.out
	go tool cover -func=coverage.out
