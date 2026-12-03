import { access } from "node:fs/promises";
import { constants } from "node:fs";
import { resolve } from "node:path";

const command = resolve("node_modules/.bin/dsh-jsonrpc-agent");
const config = resolve("runtime.cordis.yml");

const checks = [];
for (const [name, path, mode] of [
  ["runtime command", command, constants.X_OK],
  ["Cordis config", config, constants.R_OK],
]) {
  try {
    await access(path, mode);
    checks.push({ name, status: "ok", path });
  } catch (error) {
    checks.push({ name, status: "error", path, error: error.message });
  }
}

checks.push({
  name: "model credential",
  status: process.env.DEEPSEEK_API_KEY || process.env.QWEN_API_KEY ? "ok" : "warning",
  detail: "Set QWEN_API_KEY, or let Orbit inject its process-only Qwen credential into the tenant DSH child.",
});

console.log(JSON.stringify({
  runtime: "DeepSeek Harness",
  pinnedVersion: "0.1.0-rc.8",
  upstreamCommit: "141eb6fef83422698aef7a981029e843e8161534",
  checks,
}, null, 2));

if (checks.some((check) => check.status === "error")) process.exitCode = 1;
