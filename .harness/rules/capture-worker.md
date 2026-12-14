---
paths:
  - "capture-worker/**"
---

# capture-worker

A Node 22 and TypeScript worker. It reads `meerkat.github-capture-requests` from Kafka, records the product with Playwright, uploads the video to S3 and writes the result to `meerkat.github-capture-results`.

- `node-service-code-editor` owns this folder. Its prompt names other services, so name `capture-worker/` and the target files in the brief.
- The message types are in `capture-worker/kafka-logic.ts`. The Go side is in `services/core/internal/github/`. Change both sides in one PR, and match each JSON field name.
- A capture is slow and costs money. Do not make a change that can run the same request two times.
- Check with `scripts/gate capture`.
