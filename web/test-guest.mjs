import assert from "node:assert/strict";
import test, { beforeEach, mock } from "node:test";

const kept = new Map();
globalThis.localStorage = {
	getItem: (k) => kept.get(k) ?? null,
	setItem: (k, v) => void kept.set(k, v),
	removeItem: (k) => void kept.delete(k),
};
const { guest, guestState, KEY, waiting, wasGuest } = await import("./src/lib/guest.ts");
const { moveIn } = await import("./src/lib/movein.ts");

beforeEach(() => kept.clear());

const titles = () => guestState().todos.map((t) => t.title);
const fail = (status) => Object.assign(new Error("no"), { status });

/** An account that adds each source_ref once, as both backends do. `broken`
 *  is asked before every call, and `after` once it has taken effect. */
function account() {
	let id = 0;
	const todos = [];
	const server = { todos, broken: () => {}, after: () => {} };
	const call = (name, fn) => async (...args) => {
		server.broken(name, ...args);
		const out = structuredClone(fn(...args));
		server.after(name, ...args);
		return out;
	};
	server.add = call("add", ({ subitems, source_ref, ...todo }) => {
		const old = todos.find((t) => t.ref === source_ref);
		if (old) return old.deleted ? { id: 0, title: todo.title, subitems: [] } : old;
		todos.push({ id: ++id, ref: source_ref, done: false, ...todo, subitems: subitems.map((title) => ({ id: ++id, title, done: false })) });
		return todos.at(-1);
	});
	server.update = call("update", (id, patch) => Object.assign(todos.find((t) => t.id === id), patch));
	server.addSubitem = call("addSubitem", (todo, title) => {
		const t = todos.find((t) => t.id === todo);
		t.subitems.push({ id: ++id, title, done: false });
		return t;
	});
	server.updateSubitem = call("updateSubitem", (id, patch) => Object.assign(todos.flatMap((t) => t.subitems).find((s) => s.id === id), patch));
	return server;
}

test("A guest's list is changed like the server's", async () => {
	assert.equal(wasGuest(), false);
	const a = await guest.add({ title: " One ", list: "today" });
	const b = await guest.add({ title: "Two", list: "today" });
	await guest.reorder([b.id, a.id]);
	assert.deepEqual(titles(), ["Two", "One"]);
	await guest.update(a.id, { title: "First", project: "Home", urgent: true });
	const step = (await guest.addSubitem(a.id, "Step")).subitems[0];
	await guest.updateSubitem(step.id, { done: true });
	await guest.remove(b.id);
	assert.deepEqual(titles(), ["First"]);
	await guest.restore(b.id);
	assert.deepEqual(titles(), ["Two", "First"]);
	const s = guestState();
	assert.deepEqual(s.projects, [{ name: "Home", color: 0 }]);
	assert.deepEqual(s.todos[1].subitems, [{ id: step.id, title: "Step", done: true }]);
	await guest.removeSubitem(step.id);
	assert.equal(guestState().todos[1].subitems.length, 0);
	assert.equal(new Set([a.id, b.id, step.id]).size, 3);
});

test("What the server would refuse is refused here too", async () => {
	const t = await guest.add({ title: "x", list: "today" });
	for (const title of ["", " ", "x".repeat(501), "a\0b"]) await assert.rejects(guest.update(t.id, { title }));
	await assert.rejects(guest.update(t.id, { project: "x".repeat(81) }));
	await assert.rejects(guest.update(t.id, { deadline: "12345-01-01" }));
	await guest.update(t.id, { title: "😀".repeat(500) });
	for (let i = 0; i < 100; i++) await guest.addSubitem(t.id, "s");
	await assert.rejects(guest.addSubitem(t.id, "s"));
});

test("At midnight, open todos stay and finished ones drop off", async () => {
	mock.timers.enable({ apis: ["Date"], now: new Date(2027, 0, 1, 23, 0) });
	try {
		const a = await guest.add({ title: "Finished", list: "today" });
		await guest.add({ title: "Open", list: "today" });
		const c = await guest.add({ title: "Finished late", list: "today" });
		await guest.update(a.id, { done: true });
		assert.equal(guestState().todos.length, 3);
		mock.timers.setTime(new Date(2027, 0, 2, 0, 5).getTime());
		await guest.update(c.id, { done: true });
		const s = guestState();
		assert.deepEqual(s.todos.map((t) => [t.title, t.day]), [["Open", "2027-01-02"], ["Finished late", "2027-01-02"]]);
		assert.equal(waiting().length, 2);
	} finally {
		mock.timers.reset();
	}
});

test("Finished todos move only on their day, unless a move had begun", async () => {
	mock.timers.enable({ apis: ["Date"], now: new Date(2027, 0, 1, 12) });
	try {
		const done = async (title) => guest.update((await guest.add({ title, list: "today" })).id, { done: true });
		await done("Monday");
		mock.timers.setTime(new Date(2027, 0, 2, 12).getTime());
		await done("First");
		await done("Second");
		const server = account();
		server.broken = (name) => {
			if (name === "update") throw fail(502);
		};
		assert.equal((await moveIn(server)).left, 2);
		await done("Later");
		assert.equal((await moveIn(server)).left, 3);
		mock.timers.setTime(new Date(2027, 0, 3, 12).getTime());
		assert.deepEqual(titles(), []);
		await guest.add({ title: "Third", list: "today" });
		server.broken = () => {};
		assert.equal((await moveIn(server)).added, 4);
		assert.deepEqual(server.todos.map((t) => [t.title, t.done]), [["First", true], ["Second", true], ["Later", true], ["Third", false]]);
	} finally {
		mock.timers.reset();
	}
});

/** Two todos: one finished with a finished step, and one open. */
async function fill() {
	const a = await guest.add({ title: "Trip", list: "today" });
	await guest.update(a.id, { notes: "Two nights", urgent: true, keep: true, deadline: "2027-02-01", project: "Travel" });
	await guest.addSubitem(a.id, "Pack");
	const [, second] = (await guest.addSubitem(a.id, "Pack")).subitems;
	await guest.updateSubitem(second.id, { done: true });
	await guest.update(a.id, { done: true });
	await guest.add({ title: "Call", list: "today" });
	return a;
}

function arrived(server) {
	assert.equal(server.todos.length, 2);
	const [trip, call] = server.todos;
	assert.deepEqual(
		[trip.title, trip.notes, trip.urgent, trip.keep, trip.deadline, trip.project, trip.list, trip.done],
		["Trip", "Two nights", true, true, "2027-02-01", "Travel", "today", true],
	);
	assert.deepEqual(trip.subitems.map((s) => s.done), [false, true]);
	assert.deepEqual([call.title, call.done], ["Call", false]);
	assert.equal(kept.has(KEY), false);
}

test("Everything moves into the account, in order", async () => {
	await fill();
	const server = account();
	assert.deepEqual(await moveIn(server), { added: 2, left: 0, error: undefined });
	arrived(server);
});

// There are four calls. Each may fail before or after the server has done it.
for (const when of ["broken", "after"]) {
	for (let at = 1; at <= 4; at++) {
		test(`A move that fails at call ${at} (${when}) loses and doubles nothing`, async () => {
			await fill();
			const server = account();
			let calls = 0;
			server[when] = () => {
				if (++calls === at) throw new TypeError("no connection");
			};
			const first = await moveIn(server);
			assert.ok(first.error && first.left > 0);
			assert.equal((await moveIn(server)).left, 0);
			arrived(server);
		});
	}
}

test("One todo that is refused does not hold up the others", async () => {
	await fill();
	const server = account();
	server.broken = (_, todo) => {
		if (todo.title === "Trip") throw fail(400);
	};
	const { added, left } = await moveIn(server);
	assert.deepEqual([added, left], [1, 1]);
	assert.deepEqual(waiting().map((t) => t.title), ["Trip"]);
});

test("A todo changed here after a broken-off move takes the changes along", async () => {
	const a = await fill();
	const server = account();
	server.broken = (name) => {
		if (name === "updateSubitem") throw fail(502);
	};
	await moveIn(server);
	server.broken = () => {};
	await guest.update(a.id, { title: "Long trip", done: false });
	await guest.addSubitem(a.id, "Book");
	assert.equal((await moveIn(server)).left, 0);
	assert.deepEqual(server.todos.map((t) => [t.title, t.done]), [["Long trip", false], ["Call", false]]);
	assert.deepEqual(server.todos[0].subitems.map((s) => [s.title, s.done]), [["Pack", false], ["Pack", true], ["Book", false]]);
});

test("What was changed in the account since a broken-off move stays", async () => {
	await fill();
	const server = account();
	server.broken = (name) => {
		if (name === "update") throw fail(502);
	};
	await moveIn(server);
	server.broken = () => {};
	server.todos[0].title = "My trip";
	assert.equal((await moveIn(server)).left, 0);
	assert.deepEqual(server.todos.map((t) => [t.title, t.done]), [["My trip", true], ["Call", false]]);
});

test("A todo changed in another tab while it is sent is sent again", async () => {
	const t = await guest.add({ title: "Call", list: "today" });
	const server = account();
	let once = false;
	server.after = () => {
		if (once) return;
		once = true;
		guest.update(t.id, { title: "Call mum", done: true });
	};
	assert.deepEqual(await moveIn(server), { added: 1, left: 0, error: undefined });
	assert.deepEqual(server.todos.map((t) => [t.title, t.done]), [["Call mum", true]]);
});

test("A todo the account has since deleted stays deleted", async () => {
	await guest.add({ title: "Call", list: "today" });
	const server = account();
	server.after = () => {
		throw new TypeError("no connection");
	};
	await moveIn(server);
	server.after = () => {};
	server.todos[0].deleted = true;
	assert.deepEqual(await moveIn(server), { added: 0, left: 0, error: undefined });
});
