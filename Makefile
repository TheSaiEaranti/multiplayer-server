.PHONY: run build test loadtest clean fmt

run:
	go run ./cmd/server

build:
	go build -o bin/server ./cmd/server
	go build -o bin/loadtest ./tests/loadtest

test:
	go test -v -race ./...

loadtest:
	go run ./tests/loadtest -clients 100 -duration 30s

bench:
	go test -bench=. -benchmem ./...

fmt:
	go fmt ./...
	go vet ./...

clean:
	rm -rf bin/
