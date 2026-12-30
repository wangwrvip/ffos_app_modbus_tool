# ffos Modbus 调试工具构建入口。
# 目标：build/test/pack/clean 与 linux amd64/arm64 隔离构建/打包。
APP_ID := com.ffos.modbustool
GO ?= go
GOOS ?= linux

.PHONY: build test pack clean build-linux-amd64 build-linux-arm64 \
	pack-linux-amd64 pack-linux-arm64 build-arch

# 本机构建到 bin/server，供 ffos-app dev 与 make pack 使用。
build:
	mkdir -p bin
	CGO_ENABLED=0 $(GO) build -trimpath -o bin/server ./server

# 运行后端 Go 单元测试；若本机有 node 则同时跑前端纯逻辑测试（ui/app_test.mjs）。
test:
	CGO_ENABLED=0 $(GO) test ./...
	@if command -v node >/dev/null 2>&1 && [ -f ui/app_test.mjs ]; then node --test ui/app_test.mjs; else echo "跳过前端测试（node 或 ui/app_test.mjs 不存在）"; fi

# 打包本机架构应用：生成 dist/<APP_ID>.opkg。
pack: build
	mkdir -p dist
	./scripts/pack-app.sh . dist/$(APP_ID).opkg

# 清理构建产物。
clean:
	rm -rf bin dist build

# 隔离目录交叉构建指定架构，不覆盖本机 bin/。
build-arch:
	mkdir -p build/linux-$(ARCH)
	CGO_ENABLED=0 GOOS=$(GOOS) GOARCH=$(ARCH) $(GO) build -trimpath -o build/linux-$(ARCH)/server ./server

build-linux-amd64:
	$(MAKE) build-arch ARCH=amd64

build-linux-arm64:
	$(MAKE) build-arch ARCH=arm64

# 分架构打包：只把运行时白名单暂存后调用 pack-app.sh。
pack-linux-amd64: build-linux-amd64
	mkdir -p dist
	./scripts/pack-arch.sh amd64 dist/$(APP_ID)-linux-amd64.opkg

pack-linux-arm64: build-linux-arm64
	mkdir -p dist
	./scripts/pack-arch.sh arm64 dist/$(APP_ID)-linux-arm64.opkg
