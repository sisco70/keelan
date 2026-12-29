VERSION ?= $(shell cat VERSION 2>/dev/null || echo 0.1.0)
ARCH    ?= amd64
SHELL   := /bin/bash
ADB     ?= $(shell command -v adb 2>/dev/null || echo "$(ANDROID_HOME)/platform-tools/adb")

-include Makefile.local

.PHONY: help version bump-patch bump-minor bump-major tag test server deb install-deb dmg apk apk-release install-android install-android-release docs all clean

help: ## Show available targets
	@awk 'BEGIN {FS = ":.*## "} /^[a-zA-Z0-9_-]+:.*## / {printf "  \033[32m%-18s\033[0m %s\n", $$1, $$2}' $(MAKEFILE_LIST)

version: ## Print current semantic version from VERSION
	@echo "$(VERSION)"

bump-patch: ## Increment patch version (X.Y.Z -> X.Y.Z+1)
	@IFS=. read -r maj min pat < VERSION; next="$$maj.$$min.$$((pat + 1))"; echo "$$next" > VERSION; echo "VERSION bumped: $(VERSION) -> $$next"

bump-minor: ## Increment minor version (X.Y.Z -> X.Y+1.0)
	@IFS=. read -r maj min pat < VERSION; next="$$maj.$$((min + 1)).0"; echo "$$next" > VERSION; echo "VERSION bumped: $(VERSION) -> $$next"

bump-major: ## Increment major version (X.Y.Z -> X+1.0.0)
	@IFS=. read -r maj min pat < VERSION; next="$$((maj + 1)).0.0"; echo "$$next" > VERSION; echo "VERSION bumped: $(VERSION) -> $$next"

tag: ## Create annotated git tag v$(VERSION)
	git tag -a "v$(VERSION)" -m "Release v$(VERSION)"
	@echo "Created tag v$(VERSION). Push with: git push origin v$(VERSION)"

test: ## Run Go unit & race tests (server + desktop)
	cd server && go test -race ./...
	cd desktop && go test -race ./...

server: ## Build static keesync-server Linux binary
	cd server && CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -X main.version=$(VERSION)" -o dist/keesync-server ./cmd/keesync-server

deb: ## Build Ubuntu .deb (keesync daemon/CLI + Wails keesync-ui)
	./desktop/packaging/ubuntu/build-deb.sh $(VERSION) $(ARCH)

install-deb: deb ## Build and install/reinstall Ubuntu .deb locally
	sudo apt install --reinstall ./desktop/packaging/ubuntu/dist/keesync_$(VERSION)_$(ARCH).deb

dmg: ## Build macOS .dmg (includes native KeeSync.app + daemon when run on macOS)
	./desktop/packaging/macos/build-dmg.sh $(VERSION)

apk: ## Build Android 14-17 debug APK (Gradle Wrapper)
	cd android && ./gradlew assembleDebug --no-daemon

apk-release: ## Build signed Android 14-17 release APK (uses ~/.config/keesync/keystore.properties or KEESYNC_* env vars)
	cd android && ./gradlew assembleRelease --no-daemon

install-android: apk ## Build and install debug APK via adb on connected device
	"$(ADB)" install -r android/app/build/outputs/apk/debug/app-debug.apk

install-android-release: apk-release ## Build and install release APK via adb on connected device
	"$(ADB)" install -r android/app/build/outputs/apk/release/app-release.apk

docs: ## Regenerate adaptive light/dark architecture SVG from docs/architecture.d2 (requires d2)
	d2 --layout elk --theme 1 --dark-theme 200 --pad 16 --scale 0.72 docs/architecture.d2 docs/architecture.svg
	python3 docs/polish-svg.py docs/architecture.svg

all: test server deb dmg apk ## Test and build server, Ubuntu .deb, macOS .dmg, and Android APK

clean: ## Remove build artifacts
	rm -rf server/dist desktop/packaging/ubuntu/dist desktop/packaging/macos/dist android/app/build
