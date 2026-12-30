---
name: zb-devbench
description: 使用 Zero Beat 开发工作台检查本地环境、构建 APK、管理模拟器、连拍 Flutter 界面、验证离线媒体和故障恢复、查看时间线或安全回滚隔离数据时使用。适用于 ./zb、Web Inspector 和 MCP。
---

# Zero Beat 开发工作台

## 1. 常用 `./zb` CLI 速查

在仓库根目录运行。先用 `./zb --help` 查看入口，用子命令的 `--help` 核对参数。

```sh
./zb status
./zb daemon status --isolated
./zb apk debug --abi x86_64
./zb apk release
./zb emulator list --json
./zb emulator start --headless --json
./zb emulator status --json
./zb emulator theme dark
./zb emulator shot --json
./zb emulator stop --all
./zb flutter-shot integration_test/visual_smoke_test.dart --theme both --json
./zb bench start
./zb proxy presets --json
./zb media list --json
./zb snapshot list --json
./zb timeline list --kind proxy. --limit 50 --json
./zb mcp
```

按需选用命令。工作台在前台运行，另开终端发请求，用 Ctrl+C 停止服务。
只用控制台时运行 `./zb bench start --no-proxy --no-media`。
仅启动代理和媒体时加 `--no-control`。端口冲突时用 `--control-port`、`--proxy-port`、`--media-port`。
端口指定为 0 时，按启动输出的实际地址访问。

## 2. 默认端口与安全约定

| 端口 | 服务 | 常用入口 |
| --- | --- | --- |
| 19790 | Control API / Web Inspector / MCP | `/`、`/health`、`/api/status`、`/mcp` |
| 19791 | Boundary Proxy | `/p/media/audio/sample-short.wav` |
| 19793 | Media Fixture | `/manifest.json`、`/audio/sample-short.wav` |

- 默认只在本机访问。需要模拟器回连时，确认目标后执行 `./zb bench start --reverse-emulator`。
- 物理机只读。先核对 `emulator-*` 序列号，绝不把真机传给调试、切主题、截图或停止命令。
- 自动停止仅针对工作台管理的实例。显式停止其他模拟器前核对归属。
- 时间线与 MCP 输出自动脱敏。不要在命令、截图或快照说明中放入登录凭据。
- 快照默认指向隔离数据目录。回滚前自动创建 `pre-rollback` 备份，保留返回的 `pre_rollback_id`。
- 调试包可选 `x86_64` 或 `arm64-v8a`。发布包锁定 `arm64-v8a`。

## 3. MCP 工具清单

`./zb mcp` 优先连接本机默认端口，未发现服务时使用独立进程。
用 `./zb mcp --url http://127.0.0.1:19790/mcp` 明确共享运行中工作台的规则和事件。
用 `./zb mcp --standalone --target <目录>` 独立管理快照。独立模式不启动 HTTP 服务。
标准输入输出每行一个 JSON-RPC 消息。直接使用 HTTP 时向 `/mcp` 发送 POST 请求。

### 状态与守护进程

- `zb_status` 查看服务、故障、AVD、守护进程和截图批次。
- `zb_daemon_rpc` 调用本地方法，例如 `{"method":"core.info","isolated":true}`。缺少二进制时先执行 `make build`。

### 模拟器与视觉连拍

- `zb_emulator_status` 列出可用 AVD、运行中的模拟器和只读真机。
- `zb_emulator_start` 启动或复用模拟器，可设置 `avd`、`gpu`、`headless`、`reverse`。
- `zb_emulator_stop` 停止受管实例，或用 `serial` 指定模拟器。
- `zb_emulator_theme` 在 `light` 与 `dark` 之间切换。
- `zb_emulator_shot` 保存并校验 PNG，返回尺寸和路径。
- `zb_flutter_shot` 运行 `test_file`，遇到 `SHOT_READY:<name>` 时截图，返回批次清单。

### 故障注入与时间线

- `zb_fault_status` 查看模式、预设、规则命中数及待消费响应数。
- `zb_fault_set` 添加预设、移除规则或管理模拟响应队列。用 `clear` 清规则，用 `dry_run_clear` 清队列。
- `zb_timeline_list` 按 `kind` 前缀、`since_seq` 和 `limit` 读取事件。仅在明确需要时使用 `clear`。

### 快照回滚

- `zb_snapshot_manage` 支持 `create`、`list`、`rollback`。回滚要带已核对的 `snapshot_id`。

## 4. 实战 Recipes

### Recipe 1：双主题视觉回归连拍（`flutter-shot`）

确认有可用 AVD 和 Flutter 工具链。以下命令自动选择或启动模拟器。

```sh
./zb emulator status --json
./zb flutter-shot integration_test/visual_smoke_test.dart --theme both --headless --json
```

核对 `ok`、`themes` 和 `shots`，按同名场景比较浅色与深色截图。
在工作台首页刷新 Screenshot Gallery，点击缩略图放大。失败时检查 `manifest.json` 的 `errors`。
需要保留本次新启动的模拟器时加 `--keep-emulator`。

### Recipe 2：离线媒体回放与风控/断流故障注入验证（`19791` + `19793` + `timeline`）

在新工作台中执行 `./zb bench start`，另开终端运行以下命令。请求只走本机媒体路由。

```sh
api=http://127.0.0.1:19790/api
proxy=http://127.0.0.1:19791/p/media
curl -sS http://127.0.0.1:19793/manifest.json
curl -sS -i -H 'Range: bytes=0-3' "$proxy/audio/sample-short.wav"
curl -sS -H 'Content-Type: application/json' -d '{"name":"bili-risk-412","times":1}' "$api/faults/preset"
curl -sS -i "$proxy/x/demo"
curl -sS -H 'Content-Type: application/json' -d '{"name":"audio-mid-abort"}' "$api/faults/preset"
curl -sS -o /dev/null "$proxy/audio/sample-short.wav"
curl -fsS -o /dev/null "$proxy/audio/sample-short.wav"
./zb timeline list --kind proxy. --limit 20
curl -sS -X POST "$api/faults/clear"
```

依次确认范围读取返回 206 和 RIFF、风控返回 412、首次音频下载提前结束、重试成功。
在 Live Timeline 中展开 `proxy.fault` 查看命中数。若只看到模拟响应，切回 `passthrough` 后重试。

### Recipe 3：隔离数据目录 Shadow-Git 快照与安全回滚

在临时目录演练。实际恢复前先停止写入，核对目标路径和快照 ID。

```sh
work=$(mktemp -d)
echo before > "$work/state"
id=$(./zb snapshot create --target "$work" --reason before --json | python3 -c 'import json,sys; print(json.load(sys.stdin)["id"])')
echo after > "$work/state"
./zb snapshot rollback "$id" --target "$work" --json
cat "$work/state"
./zb snapshot list --target "$work"
```

确认文件内容恢复为 `before`。最新的 `pre-rollback` 快照应保存 `after` 状态。

## 5. 维护与自测约定

- 工作台仅用 Python 3 标准库，单个 Python 文件不超过 800 行。检查器无需构建或外部资源。
- CLI、HTTP 与 MCP 复用同一个运行时和设备操作实现。保持 MCP 标准输出只有协议帧。
- 运行 `python3 -m unittest discover -s scripts/zb_bench/tests -v`，再运行 `make check-docs` 与 `git diff --check`。
