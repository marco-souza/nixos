// pi --offline --no-session -ne -e ~/.pi/agent/extensions/task-checklist/check.ts --mode rpc </dev/null
import assert from "node:assert/strict";
import { Value } from "typebox/value";
import { lines, parameters, validLabels } from "./index.ts";

export default function check() {
	assert.doesNotMatch(JSON.stringify(parameters), /"pattern":/);
	const items: Parameters<typeof lines>[0] = [
		{ text: "Compile", status: "done" },
		{ text: "Run checks", status: "in_progress" },
		{ text: "Package", status: "pending" },
	];
	assert(Value.Check(parameters, { items }));
	assert(!Value.Check(parameters, { items: Array(9).fill(items[0]) }));
	assert(validLabels(items));
	for (const text of ["", " \t", "first\nsecond", "\u001b[31mred"]) {
		assert(!validLabels([{ text, status: "pending" }]));
	}
	assert.deepEqual(lines([]), []);
	assert.deepEqual(lines(items), ["Checklist · 1/3 done", "  ✓ Compile", "  ▶ Run checks", "  ○ Package"]);
	assert.deepEqual(lines(items, 3), ["Checklist · 1/3 done", "  ▶ Run checks", "/todos for all"]);
	console.error("Checklist checks passed");
}
