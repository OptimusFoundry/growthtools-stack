# Run and inspect Kafka locally

This guide starts a local broker for core and shows how to read its topics and groups. For the topics, the groups, the outbox and the rules for a consumer, read [KAFKA.md](KAFKA.md).

## Before you start

You need Docker, and `services/core/env.local` with this line:

```bash
EVENTS_BROKERS=localhost:9092
```

`EVENTS_BROKERS` is a comma-separated broker list. Core has no variable for a topic or a group, because their names are constants.

## Start the broker and core

1. Start the database and the broker, and run the migrations:

   ```bash
   cd services/core && make dev-up
   ```

2. Start the server with both roles and the Stripe listener:

   ```bash
   make dev-run
   ```

The role `workers` creates the nine `meerkat.*` topics when it starts, and then it starts the consumers and the outbox publisher. `make dev-run` runs `cmd/dev`, which has that role. If you run only `cmd/api`, no topic is created and no event is sent.

## Read topics and groups

List the topics:

```bash
docker exec growth-tools-dev-kafka kafka-topics --bootstrap-server localhost:9092 --list
```

Read the messages of one topic. This command joins no group of core:

```bash
docker exec growth-tools-dev-kafka kafka-console-consumer --bootstrap-server localhost:9092 \
  --topic meerkat.post-publish --from-beginning --property print.key=true --property print.headers=true
```

Show the members and the lag of one group:

```bash
docker exec growth-tools-dev-kafka kafka-consumer-groups --bootstrap-server localhost:9092 \
  --describe --group meerkat.post-publish.dispatch
```

## Connect the capture worker

`capture-worker/` reads `meerkat.github-capture-requests`. Its variables have other names than the variables of core:

| Variable | Value |
|---|---|
| `KAFKA_BROKERS` | the broker list. If it is empty, the worker does not connect to Kafka. |
| `KAFKA_CONSUMER_GROUP` | optional. The default is `capture-worker`. |

The service `capture-worker` in `docker-compose.yml` does not set `KAFKA_BROKERS`, so it does not read capture requests. If you run the worker on the host, set `KAFKA_BROKERS=localhost:9092`. A container in the compose network uses `kafka:29092`.

## If an event does not arrive

1. Look for the row in the table `outbox`. If there is no row, the transaction of the publish site rolled back.
2. If `published_at` is empty, the publisher did not send the row. Check that a process with the role `workers` runs and that `EVENTS_BROKERS` is correct.
3. If `published_at` has a value, show the group of the topic. If the group has no members, the consumer does not run. If the lag is 0, the consumer read the event, so search the logs for the event ID.

## Stop the stack

This command also deletes the local database:

```bash
cd services/core && make dev-down
```
