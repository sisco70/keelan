VERSION ?= $(shell cat VERSION 2>/dev/null || echo 0.1.0)
ARCH    ?= amd64
SHELL   := /bin/bash
ADB     ?= $(shell command -v adb 2>/dev/null || echo "$(ANDROID_HOME)/platform-tools/adb")

-include Makefile.local

.PHONY: help test server deb install-deb dmg apk install-android all clean

help: ## Show available targets
	@awk 'BEGIN {FS = ":.*## "} /^[a-zA-Z0-9_-]+:.*## / {printf "  \033[32m%-18s\033[0m %s\n", $$1, $$2}' $(MAKEFILE_LIST)

test: ## Run Go unit & race tests (server + desktop)
	cd server && go test -race ./...
	cd desktop && go test -race ./...

server: ## Build static keesync-server Linux binary
	cd server && CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o dist/keesync-server ./cmd/keesync-server

deb: ## Build Ubuntu .deb (keesync daemon/CLI + Wails keesync-ui)
	./desktop/packaging/ubuntu/build-deb.sh $(VERSION) $(ARCH)

install-deb: deb ## Build and install/reinstall Ubuntu .deb locally
	sudo apt install --reinstall ./desktop/packaging/ubuntu/dist/keesync_$(VERSION)_$(ARCH).deb

dmg: ## Build macOS .dmg (includes native KeeSync.app + daemon when run on macOS)
	./desktop/packaging/macos/build-dmg.sh $(VERSION)

apk: ## Build Android 14-16 debug APK (Gradle Wrapper)
	cd android && ./gradlew assembleDebug --no-daemon

install-android: apk ## Build and install APK via adb on connected device
	"$(ADB)" install -r android/app/build/outputs/apk/debug/app-debug.apk

all: test server deb dmg apk ## Test and build server, Ubuntu .deb, macOS .dmg, and Android APK

clean: ## Remove build artifacts
	rm -rf server/dist desktop/packaging/ubuntu/dist desktop/packaging/macos/dist android/app/build
