import { readFile } from "node:fs/promises";
import { homedir } from "node:os";
import { isAbsolute, join } from "node:path";
import { parseArgs } from "node:util";

const usage = "用法: node ws.mjs [--command] [--discovery <control-ws.json>] <method> [JSON params]";

function defaultDiscovery() {
  const home = homedir();
  let configDir = join(home, ".config");
  if (process.platform === "darwin") {
    configDir = join(home, "Library", "Application Support");
  } else if (process.platform === "win32") {
    configDir = process.env.APPDATA || configDir;
  } else if (process.env.XDG_CONFIG_HOME && isAbsolute(process.env.XDG_CONFIG_HOME)) {
    configDir = process.env.XDG_CONFIG_HOME;
  }
  return join(configDir, "zero-beat", "control-ws.json");
}

async function readDiscovery(path, command) {
  let discovery;
  try {
    discovery = JSON.parse(await readFile(path, "utf8"));
  } catch {
    throw new Error("无法读取 Zero WebSocket 发现文件。确认当前实例已开启 WebSocket，或用 --discovery 指定文件。");
  }
  const url = discovery?.url;
  const endpoint = typeof url === "string" && /^ws:\/\/127\.0\.0\.1:([1-9]\d{0,4})\/rpc$/.exec(url);
  if (!endpoint || Number(endpoint[1]) > 65535) {
    throw new Error("Zero WebSocket 地址须为 ws://127.0.0.1:<port>/rpc。");
  }
  const token = command ? discovery.command_token : discovery.query_token;
  if (typeof token !== "string" || !token) {
    throw new Error("发现文件缺少所选权限的连接令牌。");
  }
  const secrets = [discovery.query_token, discovery.command_token]
    .filter((value) => typeof value === "string" && value)
    .map((value) => JSON.stringify(value).slice(1, -1));
  return { url, token, secrets };
}

function readParams(raw) {
  if (raw === undefined) return undefined;
  let params;
  try {
    params = JSON.parse(raw);
  } catch {
    throw new Error("RPC 参数必须是 JSON 对象。");
  }
  if (params === null || typeof params !== "object" || Array.isArray(params)) {
    throw new Error("RPC 参数必须是 JSON 对象。");
  }
  return params;
}

function runRPC({ url, token, secrets }, method, params) {
  const socket = new WebSocket(url);
  let phase = "hello";
  let timeout;
  let finished = false;
  const interrupt = () => finish(0);

  function finish(code, message) {
    if (finished) return;
    finished = true;
    clearTimeout(timeout);
    process.exitCode = code;
    if (message) console.error(message);
    socket.close();
    // A peer that ignores the close handshake must not hold the helper open.
    setTimeout(() => process.stdout.write("", () => process.exit(code)), 500).unref();
  }

  function waitFor(ms, message) {
    clearTimeout(timeout);
    timeout = setTimeout(() => finish(1, message), ms);
  }

  function send(id, name, argumentsObject) {
    try {
      socket.send(JSON.stringify({ jsonrpc: "2.0", id, method: name, params: argumentsObject }));
    } catch {
      finish(1, "无法向 Zero 发送 RPC 请求。");
    }
  }

  function emit(message) {
    const line = JSON.stringify(message);
    if (secrets.some((value) => line.includes(value))) {
      finish(1, "Zero 回复包含连接令牌，输出已拦截。");
      return false;
    }
    process.stdout.write(line + "\n");
    return true;
  }

  process.once("SIGINT", interrupt);
  process.once("SIGTERM", interrupt);
  process.stdout.once("error", () => finish(1, "无法写出 Zero RPC 结果。"));
  waitFor(8000, "等待 Zero WebSocket 握手超时。");
  socket.addEventListener("open", () => {
    if (!finished) send(1, "core.hello", { ...(method === "core.hello" ? params : {}), token });
  });
  socket.addEventListener("message", (event) => {
    if (finished) return;
    let message;
    try {
      if (typeof event.data === "string") message = JSON.parse(event.data);
    } catch {
      // Invalid frames use the same diagnostic as other unexpected replies.
    }
    if (message?.jsonrpc !== "2.0") {
      finish(1, "收到无效的 Zero JSON-RPC 消息。");
      return;
    }
    if (phase === "stream") {
      if (message.method === "events.batch" && !Object.hasOwn(message, "id")) {
        emit(message);
      } else {
        finish(1, "收到意外的 Zero 订阅消息。");
      }
      return;
    }
    const hello = phase === "hello";
    if (message.id !== (hello ? 1 : 2) || Object.hasOwn(message, "result") === Object.hasOwn(message, "error")) {
      finish(1, "Zero JSON-RPC 响应与请求不匹配。");
    } else if (hello && method !== "core.hello") {
      if (message.error) {
        finish(1, "Zero WebSocket 鉴权失败。请核对当前实例的发现文件和所选权限。");
      } else {
        phase = "response";
        waitFor(25000, "等待 Zero RPC 响应超时。");
        send(2, method, params);
      }
    } else if (emit(message)) {
      if (message.error || method !== "events.subscribe") {
        finish(message.error ? 1 : 0);
      } else {
        clearTimeout(timeout);
        phase = "stream";
      }
    }
  });
  socket.addEventListener("error", () => finish(1, "Zero WebSocket 连接失败。"));
  socket.addEventListener("close", () => finish(1, "Zero WebSocket 已断开。"));
}

try {
  let options;
  try {
    options = parseArgs({
      allowPositionals: true,
      options: { command: { type: "boolean" }, discovery: { type: "string" }, help: { type: "boolean" } },
    });
  } catch {
    throw new Error(usage);
  }
  const { values, positionals } = options;
  if (values.help) {
    console.log(usage);
  } else {
    if (positionals.length < 1 || positionals.length > 2 || !positionals[0]) throw new Error(usage);
    if (typeof WebSocket !== "function") throw new Error("需要带内置 WebSocket 的 Node.js。");
    const [method, rawParams] = positionals;
    const params = readParams(rawParams);
    const discovery = await readDiscovery(values.discovery ?? defaultDiscovery(), values.command);
    runRPC(discovery, method, params);
  }
} catch (error) {
  console.error(error instanceof Error ? error.message : "无法访问 Zero。");
  process.exitCode = 1;
}
