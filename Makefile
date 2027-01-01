# All dependencies are in vendor/, so no network is needed.
export CGO_ENABLED ?= 0
FLAGS = -trimpath -ldflags="-s -w"

.PHONY: build arm64 dev test check deploy clean

build:            ## for this computer
	go build $(FLAGS) -o build/linht-web .

arm64:            ## for the radio
	GOOS=linux GOARCH=arm64 go build $(FLAGS) -o build/linht-web-arm64 .

dev:              ## run it here with a simulated radio: http://localhost:8080
	dev/run.sh

test:             ## tests of the server
	go vet ./...
	go test ./...

check:            ## tests of the page, needs Node 22 and Chrome
	node dev/check.mjs

deploy: arm64     ## put it on the radio that is connected by USB
	dev/deploy.sh build/linht-web-arm64

clean:
	rm -rf build
