// Kafka bridge for the capture-worker.
//
// Consumes meerkat.github-capture-requests (envelopes written by core's
// outbox publisher), runs the Playwright capture + S3 upload, and publishes
// an envelope on meerkat.github-capture-results for core's capture result
// consumer to persist.
//
// The HTTP /capture endpoint in server.ts stays around for manual local
// testing; in production the Kafka path is the one that actually runs.
//
// Env:
//   KAFKA_BROKERS       — comma-separated list (required to enable the bridge)
//   KAFKA_CONSUMER_GROUP — defaults to "capture-worker"
//   APP_URL, APP_EMAIL, APP_PASSWORD — fallback values when the request
//                                       payload omits them

import { Admin, Consumer, Kafka, Producer } from "kafkajs";
import { runCapture, uploadCommitArtifacts } from "./capture.ts";
import type { CaptureOutput } from "./capture.ts";
import {
	TOPIC_REQUESTS,
	TOPIC_RESULTS,
	buildResultMessage,
	parseCaptureRequest,
	sendWithRetry,
	topicsToCreate,
} from "./kafka-logic.ts";
import type { CaptureOutcome } from "./kafka-logic.ts";
import { runStorybookCapture } from "./storybook.ts";

export interface KafkaBridge {
	stop: () => Promise<void>;
}

export async function startKafkaBridge(
	shouldStop: () => boolean,
	onFatal: (err: unknown, willRestart: boolean) => void,
): Promise<KafkaBridge | null> {
	const brokers = (process.env.KAFKA_BROKERS ?? "")
		.split(",")
		.map((s) => s.trim())
		.filter(Boolean);
	if (brokers.length === 0) {
		console.log("[kafka] KAFKA_BROKERS empty — bridge disabled");
		return null;
	}

	const groupId = process.env.KAFKA_CONSUMER_GROUP ?? "capture-worker";
	const defaultAppUrl = process.env.APP_URL ?? "";
	const defaultEmail = process.env.APP_EMAIL ?? "";
	const defaultPassword = process.env.APP_PASSWORD ?? "";

	const kafka = new Kafka({
		clientId: "capture-worker",
		brokers,
	});

	// Make sure both topics exist before we subscribe. kafkajs' consumer
	// aborts startup with UNKNOWN_TOPIC_OR_PARTITION if the request topic
	// isn't there yet; segmentio/kafka-go (base-server) is more forgiving,
	// so without this the first capture after a clean deploy is silently
	// lost because capture-worker bails before base-server ever writes.
	const admin: Admin = kafka.admin();
	await admin.connect();
	await admin.createTopics({
		topics: topicsToCreate(),
		waitForLeaders: true,
	});
	await admin.disconnect();

	const producer: Producer = kafka.producer();
	// fromBeginning: true is safe — kafkajs resumes from committed offsets
	// on subsequent joins regardless of this flag; it only matters for the
	// first join of a consumer group. Using `true` protects us from the
	// race where a message lands before the very first subscribe lands.
	//
	// Session/rebalance timeouts are bumped well past the capture duration.
	// A full Playwright run can take 60–90s; the kafkajs defaults are
	// sessionTimeout=30s / rebalanceTimeout=60s, which means the broker
	// evicts the consumer mid-capture, never commits the offset, and
	// redelivers the same request as soon as it rejoins. The explicit
	// heartbeat loop below keeps the session alive even on the slowest
	// captures — the timeouts are a belt-and-braces ceiling.
	const consumer: Consumer = kafka.consumer({
		groupId,
		sessionTimeout: 300_000, // 5 min — at broker-side group.max.session.timeout.ms default
		rebalanceTimeout: 300_000,
		heartbeatInterval: 10_000,
	});

	consumer.on(consumer.events.CRASH, ({ payload }) => {
		onFatal(payload.error, payload.restart);
	});

	await producer.connect();
	await consumer.connect();
	await consumer.subscribe({ topic: TOPIC_REQUESTS, fromBeginning: true });

	console.log(
		`[kafka] bridge up — group=${groupId} brokers=${brokers.join(",")} requests=${TOPIC_REQUESTS} results=${TOPIC_RESULTS}`,
	);

	await consumer.run({
		// partitionsConsumedConcurrently stays at its default of 1: one capture
		// at a time across all partitions. Playwright is heavyweight and the
		// host is memory-constrained.
		eachMessage: async ({ topic, partition, message, heartbeat }) => {
			const parsed = parseCaptureRequest(message.value, message.headers);
			if (!parsed.ok) {
				// Returning commits the offset; a malformed request can never succeed.
				console.error(
					`[kafka] skipping malformed capture request: ${parsed.reason} topic=${topic} partition=${partition} offset=${message.offset}`,
				);
				return;
			}
			const { request, meta } = parsed;

			const commitLog = `${request.owner ?? ""}/${request.repo ?? ""}@${request.sha.slice(0, 7)}`;
			const diffSize = request.diff?.length ?? 0;
			console.log(
				`[kafka] capture start ${commitLog} commit_id=${request.commit_id} diff_chars=${diffSize} two_pass=${request.two_pass === true} app_url=${request.app_url ?? "(default)"}`,
			);

			// Keep the consumer-group session alive while the long-running
			// capture executes. kafkajs does NOT heartbeat in the
			// background during eachMessage — the runner loop is blocked
			// until we return — so we fire our own interval. Firing every
			// 10s is well under the 300s sessionTimeout.
			const heartbeatTimer = setInterval(() => {
				heartbeat().catch((err) => {
					console.error("[kafka] heartbeat failed during capture", err);
				});
			}, 10_000);

			try {
				const result: CaptureOutcome = { success: false };

				try {
					let output: CaptureOutput;
					if (request.story_ids && request.story_ids.length > 0) {
						output = await runStorybookCapture({
							commit: request.sha,
							storybookUrl: request.storybook_url ?? "",
							storyIds: request.story_ids,
							storyComponents: request.story_components,
						});
					} else {
						const appUrl = request.app_url || defaultAppUrl;
						if (!appUrl || !defaultEmail || !defaultPassword) {
							throw new Error(
								"missing app_url / demo credentials — set APP_URL, APP_EMAIL, APP_PASSWORD or pass app_url in the request",
							);
						}
						output = await runCapture({
							commit: request.sha,
							appUrl,
							email: defaultEmail,
							password: defaultPassword,
							goal: request.message,
							summary: request.message,
							diff: request.diff ?? "",
							twoPass: request.two_pass === true,
						});
					}
					result.success = true;
					result.step_count = output.stepCount;
					result.capture_dir = output.captureDir;
					result.uploaded = output.uploaded;
					console.log(
						`[kafka] capture ok ${commitLog} steps=${output.stepCount} uploads=${output.uploaded.length}`,
					);
				} catch (err) {
					result.error = err instanceof Error ? err.message : String(err);
					console.error(`[kafka] capture failed ${commitLog}:`, result.error);
					// Best-effort upload of whatever the agent wrote before the
					// throw — plan.json, partial transcripts, explore screenshots.
					// Without this, failed runs leave no artifacts behind because
					// the success path (runCapture) never reaches its upload step.
					try {
						const salvaged = await uploadCommitArtifacts(request.sha);
						if (salvaged.length > 0) {
							result.uploaded = salvaged;
							console.log(
								`[kafka] salvaged ${salvaged.length} artifact(s) from failed run ${commitLog}`,
							);
						}
					} catch (uploadErr) {
						console.error(
							`[kafka] failed to salvage artifacts for ${commitLog}:`,
							uploadErr,
						);
					}
				}

				const outgoing = buildResultMessage(request, meta, result);
				const outcome = await sendWithRetry({
					message: outgoing,
					send: async (m) => {
						await producer.send({
							topic: m.topic,
							messages: [{ key: m.key, value: m.value, headers: m.headers }],
						});
					},
					sleep: (ms) => new Promise((resolve) => setTimeout(resolve, ms)),
					now: () => Date.now(),
					shouldStop,
				});

				if (outcome === "gave_up") {
					// Returning commits the offset, so the capture never runs a second time.
					console.error(
						`[kafka] gave up sending capture result after retries, result lost commit_id=${request.commit_id}`,
					);
					return;
				}
				if (outcome === "stopped") {
					console.error(
						`[kafka] stopping before the capture result was sent commit_id=${request.commit_id}`,
					);
					// Throwing leaves the offset uncommitted so the request returns after restart.
					throw new Error(
						`shutdown before capture result was sent commit_id=${request.commit_id}`,
					);
				}
			} finally {
				clearInterval(heartbeatTimer);
			}
		},
	});

	return {
		stop: async () => {
			await consumer.disconnect();
			await producer.disconnect();
		},
	};
}
