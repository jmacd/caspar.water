#
# -ldflags="-s -w" strips DWARF debug info and the symbol table; -trimpath
# removes local filesystem paths from the binary.  Together these typically
# cut the OTel collector binary by ~30-40% which matters a lot when
# uploading to a BeagleBone over a slow link.
GOBUILD := go build -trimpath -ldflags="-s -w"
MANIFEST ?= build.yaml

.PHONY: all build collector.arm64 collector.bbb

all: build
	(cd build && GOOS=linux GOARCH=arm GOARM=7 $(GOBUILD) -o ../collector.bbb .)
	(cd build && GOOS=linux GOARCH=amd64 $(GOBUILD) -o ../collector.linux .)
	(cd build && GOOS=linux GOARCH=arm64 $(GOBUILD) -o ../collector.arm64 .)
	(cd build && $(GOBUILD) -o ../collector.local .)
	@rm -rf ./build

collector.arm64: build
	(cd build && GOOS=linux GOARCH=arm64 $(GOBUILD) -o ../collector.arm64 .)
	@rm -rf ./build

collector.bbb: build
	(cd build && GOOS=linux GOARCH=arm GOARM=7 $(GOBUILD) -o ../collector.bbb .)
	@rm -rf ./build

build:
	go run go.opentelemetry.io/collector/cmd/builder@v0.167.0 \
		--config "$(MANIFEST)" --skip-compilation --skip-strict-versioning=false
