BINARY := beni-studio
HOST ?= beni
GO ?= go

.PHONY: all build test deploy clean

all: build

build:
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 $(GO) build -trimpath -ldflags="-s -w" -o $(BINARY) .

test:
	$(GO) test -v ./...

deploy: build
	scp -q $(BINARY) $(HOST):/blackbox/opt/bin/$(BINARY)
	ssh $(HOST) 'chmod +x /blackbox/opt/bin/$(BINARY)'

clean:
	rm -f $(BINARY)
