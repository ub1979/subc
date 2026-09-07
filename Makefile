# =============================================================================
# Created by    : DR_OK
# Copyright (c) : Turing Logic LTD
# Created using : LYRA
# =============================================================================
# File          : Makefile
# Purpose       : Shortcuts for building, testing and running subc on Unix
# =============================================================================

# ===============================
# the binary this repository produces
BINARY := subc

# ===============================
# the only main package in the tree
PKG    := ./cmd/subc

# ===============================
# every target here is a command name, not a file, so make must never skip one
# because something on disk happens to share its name
.PHONY: all build test vet fmt clean start stop status restart logs run doctor

# =============================================================================
#  Default - what a bare `make` does
# =============================================================================

# ===============================
# vet and test before build, so a broken tree fails before producing a binary
# that looks usable
all: vet test build

# =============================================================================
#  Build
# =============================================================================

# ===============================
# -trimpath keeps local directory names out of the binary, -s -w drop the
# symbol and DWARF tables since nothing here is debugged from a core dump
build:
	go build -trimpath -ldflags "-s -w" -o $(BINARY) $(PKG)

# =============================================================================
#  Checks
# =============================================================================

# ===============================
# -race is the point of running these at all: the streaming paths hand events
# between goroutines and a data race there would be invisible otherwise
test:
	go test -race ./...

vet:
	go vet ./...

fmt:
	gofmt -w ./cmd ./internal

# =============================================================================
#  Service - background, logging to logs/subc.log
# =============================================================================

# ===============================
# these delegate to the scripts rather than duplicating their logic, so the
# make targets and the scripts can never drift apart
start:
	./start.sh

stop:
	./stop.sh

status:
	./status.sh

restart: stop start

# ===============================
# follow the log; Ctrl-C leaves the server running
logs:
	tail -f logs/subc.log

# =============================================================================
#  Foreground - for when you want to watch it
# =============================================================================

run: build
	./$(BINARY) serve

doctor: build
	./$(BINARY) doctor

# =============================================================================
#  Housekeeping
# =============================================================================

# ===============================
# only the binary: logs and credentials are deliberately left alone, since
# deleting either would destroy something the user may still need
clean:
	rm -f $(BINARY) $(BINARY).exe
