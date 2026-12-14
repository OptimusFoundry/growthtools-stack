// Pure parts of the Kafka bridge: envelope parsing, result building, topic
// specs and the result retry loop. No broker, Playwright or S3 here, so
// kafka-logic.test.ts runs without any of them.

import { randomUUID } from "node:crypto";

export const TOPIC_REQUESTS = "meerkat.github-capture-requests";
export const TOPIC_RESULTS = "meerkat.github-capture-results";

const TOPIC_PARTITIONS = 3;
const RETRY_BUDGET_MS = 300_000;
const RETRY_BACKOFF_MS = [1_000, 2_000, 4_000, 8_000, 16_000];
const RETRY_STEADY_MS = 30_000;

export interface CaptureRequestMessage {
	commit_id: string;
	sha: string;
	owner?: string;
	repo?: string;
	message?: string;
	/** Unified diff fetched server-side via the GitHub API. May be empty. */
	diff?: string;
	app_url?: string;
	/** If true, the worker runs the explore pass before recording. */
	two_pass?: boolean;
	/** Non-empty ⇒ direct-navigate Storybook capture instead of login+explore. */
	story_ids?: string[];
	/** Base URL for `{storybook_url}/iframe.html?id=...`. */
	storybook_url?: string;
	/** storyID → component name, used to name the uploaded screenshot files. */
	story_components?: Record<string, string>;
}

export interface CaptureResultMessage {
	commit_id: string;
	sha: string;
	success: boolean;
	step_count?: number;
	capture_dir?: string;
	uploaded?: { key: string; url?: string }[];
	error?: string;
	request_id: string;
}

export type CaptureOutcome = Omit<
	CaptureResultMessage,
	"commit_id" | "sha" | "request_id"
>;

export type IncomingHeaders = Record<
	string,
	Buffer | string | (Buffer | string)[] | undefined
>;

export interface EnvelopeMeta {
	id: string;
	type: string;
	account_id: string;
	resource_id: string;
	partition_key: string;
	traceparent?: string;
	trace_id?: string;
}

export type ParseResult =
	| { ok: true; request: CaptureRequestMessage; meta: EnvelopeMeta }
	| { ok: false; reason: string };

export interface OutgoingMessage {
	topic: string;
	key: string;
	value: string;
	headers: Record<string, string>;
}

export function topicsToCreate(): {
	topic: string;
	numPartitions: number;
	replicationFactor: number;
}[] {
	// No configEntries: core never alters an existing topic, so an entry here
	// would stay on the broker for good.
	return [TOPIC_REQUESTS, TOPIC_RESULTS].map((topic) => ({
		topic,
		numPartitions: TOPIC_PARTITIONS,
		replicationFactor: 1,
	}));
}

function isRecord(v: unknown): v is Record<string, unknown> {
	return typeof v === "object" && v !== null && !Array.isArray(v);
}

function str(v: unknown): string {
	return typeof v === "string" ? v : "";
}

function readHeader(
	headers: IncomingHeaders | undefined,
	name: string,
): string | undefined {
	if (!headers) return undefined;
	for (const [key, raw] of Object.entries(headers)) {
		if (key.toLowerCase() !== name) continue;
		const first = Array.isArray(raw) ? raw[0] : raw;
		if (first === undefined) return undefined;
		return first.toString();
	}
	return undefined;
}

export function parseCaptureRequest(
	value: Buffer | string | null | undefined,
	headers: IncomingHeaders | undefined,
): ParseResult {
	const raw = value?.toString();
	if (!raw) return { ok: false, reason: "empty message value" };

	let parsed: unknown;
	try {
		parsed = JSON.parse(raw);
	} catch {
		return { ok: false, reason: "message value is not JSON" };
	}
	if (!isRecord(parsed)) {
		return { ok: false, reason: "message value is not a JSON object" };
	}
	const data = parsed.data;
	if (!isRecord(data)) {
		return { ok: false, reason: "envelope data is missing or not an object" };
	}
	if (typeof data.commit_id !== "string" || data.commit_id === "") {
		return { ok: false, reason: "data.commit_id is not a non-empty string" };
	}
	if (typeof data.sha !== "string" || data.sha === "") {
		return { ok: false, reason: "data.sha is not a non-empty string" };
	}

	const meta: EnvelopeMeta = {
		id: str(parsed.id),
		type: str(parsed.type),
		account_id: str(parsed.account_id),
		resource_id: str(parsed.resource_id),
		partition_key: str(parsed.partition_key),
	};
	const traceparent = readHeader(headers, "traceparent");
	if (traceparent !== undefined) meta.traceparent = traceparent;
	const traceId = readHeader(headers, "trace_id");
	if (traceId !== undefined) meta.trace_id = traceId;

	// data was checked above for the two required fields only.
	return { ok: true, request: data as unknown as CaptureRequestMessage, meta };
}

export function buildResultMessage(
	request: CaptureRequestMessage,
	meta: EnvelopeMeta,
	output: CaptureOutcome,
): OutgoingMessage {
	const type = meta.type.startsWith("showcase.")
		? "showcase.capture.completed"
		: "github.capture.completed";

	const data: CaptureResultMessage = {
		commit_id: request.commit_id,
		sha: request.sha,
		success: output.success,
		step_count: output.step_count,
		capture_dir: output.capture_dir,
		uploaded: output.uploaded?.map((u) =>
			u.url === undefined ? { key: u.key } : { key: u.key, url: u.url },
		),
		error: output.error,
		request_id: meta.id,
	};

	const envelope = {
		id: randomUUID(),
		type,
		account_id: meta.account_id,
		resource_id: meta.resource_id || request.commit_id,
		data,
		timestamp: new Date().toISOString().replace(/\.\d{3}Z$/, "Z"),
		partition_key: request.commit_id,
	};

	const headers: Record<string, string> = {
		event_type: type,
		account_id: meta.account_id,
	};
	if (meta.traceparent !== undefined) headers.traceparent = meta.traceparent;
	if (meta.trace_id !== undefined) headers.trace_id = meta.trace_id;

	return {
		topic: TOPIC_RESULTS,
		key: request.commit_id,
		value: JSON.stringify(envelope),
		headers,
	};
}

// A stop in progress ends with exit code 0, so a fatal error then must not
// turn it into 1. A crash that kafkajs restarts needs no action from us.
export function shouldExitOnFatal(opts: {
	stopping: boolean;
	willRestart: boolean;
}): boolean {
	return !opts.stopping && !opts.willRestart;
}

export interface SendWithRetryOptions<T> {
	message: T;
	send: (message: T) => Promise<void>;
	sleep: (ms: number) => Promise<void>;
	now: () => number;
	shouldStop: () => boolean;
	log?: (line: string, err: unknown) => void;
}

export async function sendWithRetry<T>(
	opts: SendWithRetryOptions<T>,
): Promise<"sent" | "gave_up" | "stopped"> {
	const { message, send, sleep, now, shouldStop } = opts;
	const log =
		opts.log ?? ((line: string, err: unknown) => console.error(line, err));

	let firstFailureAt: number | undefined;
	for (let attempt = 1; ; attempt++) {
		try {
			await send(message);
			return "sent";
		} catch (err) {
			log(`[kafka] result send failed attempt=${attempt}`, err);
		}

		const failedAt = now();
		firstFailureAt ??= failedAt;
		if (shouldStop()) return "stopped";
		if (failedAt - firstFailureAt >= RETRY_BUDGET_MS) return "gave_up";

		await sleep(RETRY_BACKOFF_MS[attempt - 1] ?? RETRY_STEADY_MS);
		if (shouldStop()) return "stopped";
	}
}
