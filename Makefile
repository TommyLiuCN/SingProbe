GO ?= go
NPM ?= npm
PKGS ?= ./...

.PHONY: build controller agent web test test-go test-web test-ui race vet e2e clean

build: controller agent

controller: test-ui | bin
	CGO_ENABLED=1 $(GO) build -mod=readonly -trimpath -tags ui -o bin/singprobe ./cmd/singprobe

agent: | bin
	CGO_ENABLED=0 $(GO) build -mod=readonly -trimpath -o bin/singprobe-agent ./cmd/singprobe-agent

bin:
	mkdir -p $@

# Record only successful installs. Removing node_modules also removes the stamp.
%/node_modules/.singprobe-ci: %/package.json %/package-lock.json
	cd $* && $(NPM) ci --no-audit --no-fund
	touch $@

web: web/node_modules/.singprobe-ci
	cd web && $(NPM) run build

# Check the exact files about to be embedded, including lazy chunks and fonts.
test-ui: web
	$(GO) test -mod=readonly -tags ui -run '^TestEmbeddedUI$$' .

test: test-go test-web

test-go:
	CGO_ENABLED=1 $(GO) test -mod=readonly -count=1 $(TEST_FLAGS) $(PKGS)

test-web: web/node_modules/.singprobe-ci
	cd web && $(NPM) test

race:
	CGO_ENABLED=1 $(GO) test -mod=readonly -race $(TEST_FLAGS) $(PKGS)

vet:
	CGO_ENABLED=1 $(GO) vet -mod=readonly $(PKGS)

e2e: build e2e/node_modules/.singprobe-ci
	cd e2e && $(NPM) test -- $(E2E_ARGS)

clean:
	rm -f bin/singprobe bin/singprobe-agent
	rm -rf web/dist
