# Uso: make test | make build | make dist VERSION=v1.0.0
VERSION ?= dev
LDFLAGS := -s -w -X main.version=$(VERSION)
TARGETS := linux/amd64 linux/arm64 linux/arm darwin/amd64 darwin/arm64 windows/amd64 windows/arm64
DIST    := dist

.PHONY: test build dist clean

test:
	go vet ./...
	go test -race ./...

build:
	CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o power-agent ./cmd/power-agent

# Un archivo por plataforma: power-agent_<version>_<os>_<arch>.tar.gz (.zip en Windows) + SHA256SUMS.
dist: clean
	@mkdir -p $(DIST)
	@set -e; for t in $(TARGETS); do \
		os=$${t%/*}; arch=$${t#*/}; name=power-agent_$(VERSION)_$${os}_$${arch}; \
		[ "$$arch" = arm ] && name=$${name}v7; \
		ext=; [ "$$os" = windows ] && ext=.exe; \
		mkdir -p $(DIST)/$$name; \
		echo "==> $$name"; \
		GOOS=$$os GOARCH=$$arch GOARM=7 CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" \
			-o $(DIST)/$$name/power-agent$$ext ./cmd/power-agent; \
		cp ../README.md ../README.es.md $(DIST)/$$name/; \
		if [ "$$os" = windows ]; then (cd $(DIST) && zip -qr $$name.zip $$name); \
		else tar -C $(DIST) -czf $(DIST)/$$name.tar.gz $$name; fi; \
		rm -rf $(DIST)/$$name; \
	done
	@cd $(DIST) && sha256sum *.tar.gz *.zip > SHA256SUMS && cat SHA256SUMS

clean:
	rm -rf $(DIST) power-agent power-agent.exe
