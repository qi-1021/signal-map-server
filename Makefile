.PHONY: build test vet run migrate clean

BIN := bin/signalmapd
PKG := ./cmd/signalmapd

build:
	mkdir -p bin
	CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o $(BIN) $(PKG)

test:
	go test ./...

vet:
	go vet ./...

run:
	go run $(PKG) serve

migrate:
	go run $(PKG) migrate

clean:
	rm -rf bin data
