# List available commands.
default:
    @just --list

# Build ./bin/belay.
build:
    go build -o bin/belay ./cmd/belay

# Build and install belay onto PATH (GOPATH/bin).
install: build
    go install ./cmd/belay

# Run the test suite.
test:
    go test ./...

# Format check, vet, and race tests (what CI runs).
check:
    test -z "$(gofmt -l .)" || (gofmt -l . && false)
    go vet ./...
    go test -race ./...
