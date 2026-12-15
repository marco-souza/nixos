// pi gets the browser_* tools from the chrome-relay Claude plugin in this same
// checkout: one MCP server and one browser extension for both agents.
import { realpathSync } from "node:fs";
import { fileURLToPath } from "node:url";

const server = fileURLToPath(
	new URL("../../../../claude/.claude/plugins/marco-plugins/chrome-relay/server/index.ts", "file://" + realpathSync(fileURLToPath(import.meta.url))),
);

export default function (pi) {
	pi.registerMcpServer("chrome-relay", { command: "bun", args: [server], exposure: "direct" });
}
