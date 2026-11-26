.PHONY: dev test build build-linux iso clean

dev:
	cd server && go run ./cmd/pisod --dev

test:
	cd server && go test -v ./...

build:
	mkdir -p bin
	cd server && go build -o ../bin/pisod ./cmd/pisod

build-linux:
	mkdir -p bin
	cd server && CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -ldflags="-s -w" -o ../bin/pisod-linux-amd64 ./cmd/pisod

iso:
	sudo ./installer/build-iso.sh

clean:
	rm -rf bin data installer/work
