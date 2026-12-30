import assert from "node:assert/strict";
import test from "node:test";
import { inboxGroups, matches } from "./src/lib/lists.ts";

const inbox = [
	{ title: "First", source: "chat", project: "", deadline: "" },
	{ title: "Second", source: "mail", project: "Zoo", deadline: "2027-01-02" },
	{ title: "Third", source: "chat", project: "alpha", deadline: "2026-12-31" },
	{ title: "Fourth", source: "mail", project: "Zoo", deadline: "2026-12-31" },
].map((t) => ({ notes: "", added_by: "", subitems: [], ...t }));

function groups(sort, query = "") {
	return inboxGroups(inbox, sort, query).map(([key, todos]) => [key, ...todos.map((t) => t.title)]);
}

test("Inbox keeps newest first within each group and puts missing values last", () => {
	assert.deepEqual(groups("source"), [["chat", "First", "Third"], ["mail", "Second", "Fourth"]]);
	assert.deepEqual(groups("project"), [["alpha", "Third"], ["Zoo", "Second", "Fourth"], ["", "First"]]);
	assert.deepEqual(groups("deadline"), [["2026-12-31", "Third", "Fourth"], ["2027-01-02", "Second"], ["", "First"]]);
	assert.deepEqual(groups("deadline", " ZOO "), [["2026-12-31", "Fourth"], ["2027-01-02", "Second"]]);
	assert.deepEqual(groups("source", "absent"), []);
});

test("Search checks task text, steps and attribution literally", () => {
	const todo = { ...inbox[1], notes: "50%_Off", subitems: [{ title: "Pack bags" }], added_by: "Laptop" };
	for (const text of ["", " sec ", "50%_off", "BAGS", "zoo", "mail", "laptop"]) assert.ok(matches(todo, text));
	assert.ok(!matches(todo, ".*"));
});
