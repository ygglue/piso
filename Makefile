.PHONY: dev dev-once test build build-pkg build-linux keygen pack-update iso clean

VERSION ?= 1.0.0

dev:
	node scripts/dev.mjs

dev-once:
	cd server && go run ./cmd/pisod --dev

test:
	cd server && go test -v ./...

build:
	mkdir -p bin
	cd server && go build -ldflags="-X piso/server/internal/version.Version=$(VERSION)" -o ../bin/pisod ./cmd/pisod

build-pkg:
	mkdir -p bin
	cd server && go build -o ../bin/pisopkg ./cmd/pisopkg

build-linux:
	mkdir -p bin
	cd server && CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -ldflags="-s -w -X piso/server/internal/version.Version=$(VERSION)" -o ../bin/pisod-linux-amd64 ./cmd/pisod

keygen: build-pkg
	./bin/pisopkg keygen --priv ./update-priv.key --pub ./update-pub.key

pack-update: build-linux build-pkg
	./bin/pisopkg pack --binary ./bin/pisod-linux-amd64 --key ./update-priv.key --version $(VERSION) --arch linux/amd64 --out ./bin/piso-update-$(VERSION)-linux-amd64.tar.gz

iso:
	sudo ./installer/build-iso.sh

clean:
	rm -rf bin data installer/work
