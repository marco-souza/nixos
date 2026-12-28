import { StringEnum } from "@earendil-works/pi-ai";
import type { ExtensionAPI, ExtensionContext, Theme } from "@earendil-works/pi-coding-agent";
import { truncateToWidth } from "@earendil-works/pi-tui";
import { type Static, Type } from "typebox";
import { Value } from "typebox/value";

const key = "task-checklist";
const checklist = Type.Array(Type.Object({
	text: Type.String({ minLength: 1, maxLength: 120 }),
	status: StringEnum(["pending", "in_progress", "done"] as const),
}), { maxItems: 8 });
export const parameters = Type.Object({ items: Type.Optional(checklist) });
type Checklist = Static<typeof checklist>;

// Keep regexes out of the provider-facing schema; validate terminal text locally.
export function validLabels(items: Checklist): boolean {
	return items.every(({ text }) => text.trim() !== "" && !/[\u0000-\u001f\u007f-\u009f\u2028\u2029]/u.test(text));
}

const markers = { pending: "○", in_progress: "▶", done: "✓" };
const colors = { pending: "muted", in_progress: "accent", done: "success" } as const;

function progress(items: Checklist): string {
	return `${items.filter(({ status }) => status === "done").length}/${items.length} done`;
}

export function lines(items: Checklist, limit = Infinity, theme?: Theme): string[] {
	if (!items.length) return [];
	const title = `Checklist · ${progress(items)}`;
	const heading = theme ? theme.bold(title) : title;
	const rows = items.map(({ text, status }) => {
		const row = `  ${markers[status]} ${text}`;
		return theme ? theme.fg(colors[status], row) : row;
	});
	if (rows.length + 1 <= limit) return [heading, ...rows];
	const active = items.findIndex(({ status }) => status === "in_progress");
	const next = active >= 0 ? active : items.findIndex(({ status }) => status === "pending");
	const start = Math.max(next, 0);
	const hint = "/todos for all";
	return [heading, ...rows.slice(start, start + limit - 2), theme ? theme.fg("dim", hint) : hint];
}

export default function (pi: ExtensionAPI) {
	let items: Checklist = [];

	function show(ctx: ExtensionContext) {
		if (!ctx.hasUI) return;
		if (!items.length) return ctx.ui.setWidget(key, undefined);
		if (ctx.mode !== "tui") return ctx.ui.setWidget(key, lines(items));
		ctx.ui.setWidget(key, (tui, theme) => ({
			render(width) {
				const limit = Math.max(3, Math.floor(tui.terminal.rows / 3));
				return lines(items, limit, theme).map(row => truncateToWidth(row, width));
			},
			invalidate() {},
		}), { placement: "aboveEditor" });
	}

	function save(next: Checklist, ctx: ExtensionContext) {
		if (!validLabels(next)) throw new Error("Checklist items must be non-blank single lines without control characters.");
		pi.appendEntry(key, next);
		items = next;
		show(ctx);
	}

	function restore(_: unknown, ctx: ExtensionContext) {
		const last = ctx.sessionManager.getBranch().findLast(e => e.type === "custom" && e.customType === key);
		items = last?.type === "custom" && Value.Check(checklist, last.data) && validLabels(last.data) ? last.data : [];
		show(ctx);
	}
	pi.on("session_start", restore);
	pi.on("session_tree", restore);

	pi.registerTool({
		name: "task_checklist",
		label: "Checklist",
		description: "Show the current task checklist (omit items), replace it (send all items), or clear it (items: []).",
		promptSnippet: "Track a short checklist for the current task above the editor",
		promptGuidelines: [
			"Use task_checklist for multi-step work only. Replace the previous checklist when starting a new task. Keep items short, mark the current step in_progress, and mark finished steps done.",
			"Use task_checklist only for the task in progress, not future work. Leave backlog.md to the user unless they ask you to edit it.",
		],
		parameters,
		executionMode: "sequential",
		async execute(_id, params, _signal, _update, ctx) {
			if (params.items) save(params.items, ctx);
			const text = !items.length ? "Checklist empty" : params.items ? progress(items) : lines(items).join("\n");
			return { content: [{ type: "text", text }], details: undefined };
		},
	});

	pi.registerCommand("todos", {
		description: "Show the current checklist, or /todos clear to clear it",
		handler: async (args, ctx) => {
			if (args.trim() === "clear") return save([], ctx);
			ctx.ui.notify(lines(items).join("\n") || "Checklist empty", "info");
		},
	});
}
