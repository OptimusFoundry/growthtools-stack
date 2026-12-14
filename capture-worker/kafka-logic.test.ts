import assert from "node:assert/strict";
import { test } from "node:test";
import {
	buildResultMessage,
	parseCaptureRequest,
	sendWithRetry,
	shouldExitOnFatal,
	topicsToCreate,
} from "./kafka-logic.ts";
import type { IncomingHeaders } from "./kafka-logic.ts";

const COMMIT_ID = "11111111-1111-4111-8111-111111111111";

function envelope(over: Record<string, unknown> = {}, data?: unknown): string {
	return JSON.stringify({
		id: "22222222-2222-4222-8222-222222222222",
		type: "github.capture.requested",
		account_id: "33333333-3333-4333-8333-333333333333",
		resource_id: "res-1",
		partition_key: COMMIT_ID,
		timestamp: "2026-12-14T10:00:00Z",
		data: data ?? { commit_id: COMMIT_ID, sha: "abcdef1234567" },
		...over,
	});
}

function parseOk(value: string, headers: IncomingHeaders = {}) {
	const parsed = parseCaptureRequest(value, headers);
	assert.equal(parsed.ok, true);
	if (!parsed.ok) throw new Error("unreachable");
	return parsed;
}

test("parse rejects bad input", () => {
	const values = [
		"",
		"not json",
		"[]",
		'"text"',
		JSON.stringify({ id: "x", type: "github.capture.requested" }),
		envelope({ data: null }),
		envelope({ data: "text" }),
		envelope({}, { commit_id: "", sha: "abc" }),
		envelope({}, { commit_id: COMMIT_ID }),
		JSON.stringify({ commit_id: COMMIT_ID, sha: "abc" }),
	];
	for (const value of values) {
		const parsed = parseCaptureRequest(value, {});
		assert.equal(parsed.ok, false, value);
		if (!parsed.ok) assert.notEqual(parsed.reason, "");
	}
});

test("parse accepts a showcase request", () => {
	const { request } = parseOk(
		envelope(
			{ type: "showcase.capture.requested" },
			{ commit_id: "job-1", sha: "job-1", owner: "", repo: "", message: "" },
		),
	);
	assert.equal(request.commit_id, "job-1");
	assert.equal(request.sha, "job-1");
});

test("parse reads headers", () => {
	const { meta } = parseOk(envelope(), {
		traceparent: Buffer.from("00-abc-def-01"),
		Trace_Id: "0123456789abcdef0123456789abcdef",
	});
	assert.equal(meta.traceparent, "00-abc-def-01");
	assert.equal(meta.trace_id, "0123456789abcdef0123456789abcdef");
});

test("result type follows the request type", () => {
	const types = [
		"showcase.capture.requested",
		"github.capture.requested",
		"",
	];
	const got = types.map((type) => {
		const { request, meta } = parseOk(envelope({ type }));
		const msg = buildResultMessage(request, meta, { success: true });
		return (JSON.parse(msg.value) as { type: string }).type;
	});
	assert.deepEqual(got, [
		"showcase.capture.completed",
		"github.capture.completed",
		"github.capture.completed",
	]);
});

test("result echoes and keys", () => {
	const { request, meta } = parseOk(envelope(), {
		traceparent: "00-abc-def-01",
		trace_id: "0123456789abcdef0123456789abcdef",
	});
	const first = buildResultMessage(request, meta, {
		success: true,
		uploaded: [{ key: "a.png" }],
	});
	const second = buildResultMessage(request, meta, { success: true });
	const body = JSON.parse(first.value) as {
		id: string;
		account_id: string;
		resource_id: string;
		partition_key: string;
		data: { request_id: string; uploaded: Record<string, unknown>[] };
	};

	assert.equal(first.key, COMMIT_ID);
	assert.equal(body.partition_key, COMMIT_ID);
	assert.equal(body.account_id, meta.account_id);
	assert.equal(body.resource_id, "res-1");
	assert.equal(body.data.request_id, meta.id);
	assert.equal("url" in (body.data.uploaded[0] ?? {}), false);
	assert.equal(first.headers.traceparent, "00-abc-def-01");
	assert.equal(first.headers.trace_id, "0123456789abcdef0123456789abcdef");
	assert.equal(first.headers.event_type, "github.capture.completed");
	assert.notEqual(body.id, (JSON.parse(second.value) as { id: string }).id);
});

test("result with no account or trace", () => {
	const { request, meta } = parseOk(
		JSON.stringify({ data: { commit_id: COMMIT_ID, sha: "abc" } }),
	);
	const msg = buildResultMessage(request, meta, {
		success: false,
		error: "boom",
	});
	const body = JSON.parse(msg.value) as {
		account_id: string | null;
		resource_id: string;
		timestamp: string;
		data: { success: boolean; error: string };
	};

	assert.equal(body.account_id, "");
	assert.equal(body.resource_id, COMMIT_ID);
	assert.equal(body.data.success, false);
	assert.equal(body.data.error, "boom");
	assert.equal("traceparent" in msg.headers, false);
	assert.equal("trace_id" in msg.headers, false);
	assert.match(body.timestamp, /^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\dZ$/);
});

test("topics to create", () => {
	const topics = topicsToCreate();
	assert.equal(topics.length, 2);
	for (const t of topics) {
		assert.equal(t.numPartitions, 3);
		assert.equal(t.replicationFactor, 1);
		assert.equal("configEntries" in t, false);
	}
});

test("fatal error exit decision", () => {
	const cases = [
		{ stopping: false, willRestart: false, want: true },
		{ stopping: false, willRestart: true, want: false },
		{ stopping: true, willRestart: false, want: false },
		{ stopping: true, willRestart: true, want: false },
	];
	for (const { stopping, willRestart, want } of cases) {
		assert.equal(
			shouldExitOnFatal({ stopping, willRestart }),
			want,
			`stopping=${stopping} willRestart=${willRestart}`,
		);
	}
});

function fakeClock() {
	let t = 0;
	const waits: number[] = [];
	return {
		waits,
		now: () => t,
		sleep: async (ms: number) => {
			waits.push(ms / 1000);
			t += ms;
		},
	};
}

test("retry succeeds on the third try", async () => {
	const clock = fakeClock();
	const message = { id: "m" };
	const seen: object[] = [];
	const result = await sendWithRetry({
		message,
		send: async (m) => {
			seen.push(m);
			if (seen.length < 3) throw new Error("down");
		},
		sleep: clock.sleep,
		now: clock.now,
		shouldStop: () => false,
		log: () => {},
	});

	assert.equal(result, "sent");
	assert.equal(seen.length, 3);
	assert.ok(seen.every((m) => m === message));
	assert.deepEqual(clock.waits, [1, 2]);
});

test("retry gives up after the budget", async () => {
	const clock = fakeClock();
	let attempts = 0;
	const result = await sendWithRetry({
		message: {},
		send: async () => {
			attempts++;
			throw new Error("down");
		},
		sleep: clock.sleep,
		now: clock.now,
		shouldStop: () => false,
		log: () => {},
	});

	assert.equal(result, "gave_up");
	assert.deepEqual(clock.waits, [1, 2, 4, 8, 16, ...Array<number>(9).fill(30)]);
	assert.equal(attempts, clock.waits.length + 1);
	assert.ok(clock.now() >= 300_000);
});

test("first attempt runs during a stop", async () => {
	let attempts = 0;
	const result = await sendWithRetry({
		message: {},
		send: async () => {
			attempts++;
		},
		sleep: async () => {},
		now: () => 0,
		shouldStop: () => true,
		log: () => {},
	});

	assert.equal(result, "sent");
	assert.equal(attempts, 1);
});

test("retry stops on shutdown", async () => {
	for (const stopDuringWait of [false, true]) {
		let stopping = !stopDuringWait;
		let attempts = 0;
		const result = await sendWithRetry({
			message: {},
			send: async () => {
				attempts++;
				throw new Error("down");
			},
			sleep: async () => {
				stopping = true;
			},
			now: () => 0,
			shouldStop: () => stopping,
			log: () => {},
		});

		assert.equal(result, "stopped");
		assert.equal(attempts, 1);
	}
});

