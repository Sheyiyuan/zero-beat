# zero-beat 单仓 Makefile（仓库根目录）
#
# 目录结构：core / tui / mobile / site，根目录单 go.mod 管理 Go 代码。
# 所有目标从本目录执行。

SHELL := /bin/bash
BINARY := zero
VERSION ?= 1.0.1
GO ?= go
PYTHON ?= python3
PNPM ?= pnpm
GIT ?= git
DART ?= dart
LDFLAGS ?= -s -w -X main.version=$(VERSION) -X github.com/sheyiyuan/zero-beat/core/session.CoreVersion=$(VERSION)

CORE := core
TUI := tui
MOBILE := mobile
SITE := site

.DEFAULT_GOAL := all

MOBILE_GO := $(MOBILE)/rpc $(MOBILE)/runtime $(MOBILE)/wire $(MOBILE)/cmd $(MOBILE)/tool

.PHONY: all help version build run demo test vet fmt fmt-check install-hooks tidy \
	check check-deps check-docs check-site \
	check-mobile-bindings check-mobile mobile-lib-host mobile-android \
	site-install site-sync site-build site-dev \
	verify release-check release clean distclean

all: check build

help:
	@printf '%s\n' \
		'zero-beat 单仓开发入口（仓库根目录）' \
		'' \
		'  make help                  显示本帮助' \
		'  make all                   check + build（默认）' \
		'  make check                 fmt-check + vet + core/tui test + 文档链接 + git diff --check' \
		'  make build                 构建 bin/zero（TUI）' \
		'  make run                   直接运行 TUI' \
		'  make demo                  打印一帧示例界面' \
		'  make test / vet            只跑 core/tui 测试 / go vet' \
		'  make fmt / fmt-check       格式化 / 检查格式' \
		'  make install-hooks         启用仓库 .githooks（commit 前自动检查 gofmt 与空白）' \
		'  make tidy                  整理根目录 go.mod/go.sum' \
		'  make check-deps            四平台 core 依赖边界与编译' \
		'  make check-docs            Markdown 链接 + 空白检查' \
		'  make check-mobile-bindings Go/Dart 类型契约、生成漂移与静态分析（需 Dart）' \
		'  make check-mobile          绑定检查 + Mobile Go 测试 + RPC Dart 测试 + flutter test' \
		'  make mobile-lib-host       构建宿主机 mobile/build/libzero.so（供原生 RPC / 同步互通测试）' \
		'  make mobile-android        构建 16KB 对齐的 libzero.so 与 Android release/debug APK' \
		'  make site-install          安装站点依赖' \
		'  make site-build            读取 TUI/Mobile 文档并构建站点' \
		'  make verify                check + check-deps + check-site' \
		'  make release-check         goreleaser check' \
		'  make release               goreleaser release --clean' \
		'  make clean / distclean     清构建产物 / 连站点 node_modules 一起清'

version:
	@if [ -x bin/$(BINARY) ]; then ./bin/$(BINARY) version; else $(GO) run ./$(TUI)/cmd/$(BINARY) version; fi

build:
	@mkdir -p bin
	$(GO) build -trimpath -ldflags "$(LDFLAGS)" -o $(CURDIR)/bin/$(BINARY) ./$(TUI)/cmd/$(BINARY)

run:
	$(GO) run ./$(TUI)/cmd/$(BINARY)

demo:
	$(GO) run ./$(TUI)/cmd/$(BINARY) demo

test:
	$(GO) test ./$(CORE)/... ./$(TUI)/...

vet:
	$(GO) vet ./$(CORE)/... ./$(TUI)/...

fmt:
	gofmt -w $(CORE) $(TUI) $(MOBILE_GO)

fmt-check:
	@files="$$(gofmt -l $(CORE) $(TUI) $(MOBILE_GO))" || exit 1; \
	if [ -n "$$files" ]; then echo "$$files"; exit 1; fi

install-hooks:
	$(GIT) config core.hooksPath .githooks
	@chmod +x .githooks/pre-commit
	@echo "✓ 已启用仓库 Git hooks (.githooks/pre-commit)"

tidy:
	$(GO) mod tidy

check: fmt-check vet test check-docs

check-deps:
	$(PYTHON) scripts/check-core-deps.py

check-docs:
	$(PYTHON) scripts/check-doc-links.py
	$(GIT) diff --check

check-mobile-bindings:
	$(GO) -C $(MOBILE) test ./tool/core-bindings/...
	DART="$(DART)" $(GO) -C $(MOBILE) run ./tool/core-bindings/cmd/generate -check
	cd $(MOBILE)/packages/zero_beat_core && $(DART) pub get --offline && $(DART) analyze && $(DART) run test/contract_test.dart

check-mobile: check-mobile-bindings
	$(GO) vet ./$(MOBILE)/...
	$(GO) test ./$(MOBILE)/wire/... ./$(MOBILE)/runtime/... ./$(MOBILE)/rpc/... ./$(MOBILE)/tool/...
	cd $(MOBILE)/packages/zero_beat_rpc && $(DART) analyze && $(DART) test
	bash -c 'source $(MOBILE)/tool/dev-env.sh && cd $(MOBILE)/app && flutter analyze --no-pub && flutter test --no-pub'

mobile-lib-host:
	cd $(MOBILE) && GO="$(GO)" ./scripts/build-lib.sh build/libzero.so

mobile-android:
	bash -c 'source $(MOBILE)/tool/dev-env.sh && cd $(MOBILE) && GO="$(GO)" ./scripts/build-apk.sh'

site-install:
	$(PNPM) -C $(SITE) install --frozen-lockfile

site-sync:
	$(PNPM) -C $(SITE) run sync

site-build: site-install
	$(PNPM) -C $(SITE) run build

site-dev: site-install
	$(PNPM) -C $(SITE) run dev

check-site: site-build

release-check:
	goreleaser check

release:
	goreleaser release --clean

verify: check check-deps check-site

clean:
	rm -rf bin dist $(SITE)/.vitepress/dist

distclean: clean
	rm -rf $(SITE)/node_modules
