APP_ID := com.ffos.net-tools
TOOLS_VERSION := 1
GO ?= go
GOARCH ?= $(shell $(GO) env GOARCH)
GOOS ?= linux
TOOLS_DIR := third_party/tools/v$(TOOLS_VERSION)/linux-$(GOARCH)

.PHONY: build test pack clean fetch-tools \
	build-linux-amd64 build-linux-arm64 pack-linux-amd64 pack-linux-arm64

# 下载并解包随包 ss/ethtool 运行时（amd64/arm64）。
# 产物在 third_party/tools/v1/linux-<arch>/，构建时复制到 bin/、lib/。
fetch-tools:
	mkdir -p third_party/tools/v$(TOOLS_VERSION)
	./scripts/fetch-tools.sh amd64
	./scripts/fetch-tools.sh arm64

# 本机构建：生成 bin/server，并复制随包 ss/ethtool 与依赖库到 bin/、lib/。
build:
	mkdir -p bin
	@if [ ! -x "$(TOOLS_DIR)/bin/ss" ] || [ ! -x "$(TOOLS_DIR)/bin/ethtool" ]; then \
		echo "缺少 $(TOOLS_DIR)/bin/{ss,ethtool}，请先执行 make fetch-tools" >&2; exit 1; fi
	CGO_ENABLED=0 $(GO) build -trimpath -o bin/server ./server
	cp "$(TOOLS_DIR)/bin/ss" bin/ss
	cp "$(TOOLS_DIR)/bin/ethtool" bin/ethtool
	chmod 0755 bin/ss bin/ethtool
	@rm -rf lib && mkdir -p lib
	cp -RL "$(TOOLS_DIR)/lib/." lib/

# 单元测试：Go 测试不依赖真实外部命令（解析/命令构造用桩覆盖）；
# 本机有 node 时追加前端自检 scripts/ui_check.js（零依赖 DOM 桩），无 node 时跳过并提示。
test:
	CGO_ENABLED=0 $(GO) test ./...
	@if command -v node >/dev/null 2>&1; then node scripts/ui_check.js; else echo "未找到 node，跳过前端自检 scripts/ui_check.js"; fi

pack: build
	mkdir -p dist
	./scripts/pack-app.sh . dist/$(APP_ID).opkg

clean:
	rm -rf bin dist lib third_party .tmp

# 隔离目录交叉构建，不覆盖本机 bin/。
build-linux-amd64:
	$(MAKE) build-arch ARCH=amd64

build-linux-arm64:
	$(MAKE) build-arch ARCH=arm64

.PHONY: build-arch
build-arch:
	mkdir -p build/linux-$(ARCH)/bin build/linux-$(ARCH)/lib
	@if [ ! -x "third_party/tools/v$(TOOLS_VERSION)/linux-$(ARCH)/bin/ss" ] || \
	    [ ! -x "third_party/tools/v$(TOOLS_VERSION)/linux-$(ARCH)/bin/ethtool" ]; then \
		echo "缺少 third_party/tools/v$(TOOLS_VERSION)/linux-$(ARCH)/bin/{ss,ethtool}，请先执行 make fetch-tools" >&2; exit 1; fi
	CGO_ENABLED=0 GOOS=linux GOARCH=$(ARCH) $(GO) build -trimpath -o build/linux-$(ARCH)/bin/server ./server
	cp "third_party/tools/v$(TOOLS_VERSION)/linux-$(ARCH)/bin/ss" build/linux-$(ARCH)/bin/ss
	cp "third_party/tools/v$(TOOLS_VERSION)/linux-$(ARCH)/bin/ethtool" build/linux-$(ARCH)/bin/ethtool
	chmod 0755 build/linux-$(ARCH)/bin/ss build/linux-$(ARCH)/bin/ethtool
	cp -RL "third_party/tools/v$(TOOLS_VERSION)/linux-$(ARCH)/lib/." build/linux-$(ARCH)/lib/

pack-linux-amd64: build-linux-amd64
	mkdir -p dist
	./scripts/pack-arch.sh amd64 dist/$(APP_ID)-linux-amd64.opkg

pack-linux-arm64: build-linux-arm64
	mkdir -p dist
	./scripts/pack-arch.sh arm64 dist/$(APP_ID)-linux-arm64.opkg
