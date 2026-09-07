BINARY := subc
PKG    := ./cmd/subc

.PHONY: all build test vet fmt clean start stop status restart logs run doctor

all: vet test build

build:
	go build -trimpath -ldflags "-s -w" -o $(BINARY) $(PKG)

test:
	go test -race ./...

vet:
	go vet ./...

fmt:
	gofmt -w ./cmd ./internal

# Background service, logging to logs/subc.log
start:
	./start.sh

stop:
	./stop.sh

status:
	./status.sh

restart: stop start

logs:
	tail -f logs/subc.log

# Foreground, for when you want to watch it
run: build
	./$(BINARY) serve

doctor: build
	./$(BINARY) doctor

clean:
	rm -f $(BINARY) $(BINARY).exe
