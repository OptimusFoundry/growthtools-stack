# Shape: worker

A worker card adds a Kafka event flow for a backend card. A card is the Aijira ticket that you build. The rules are K-1 to K-5 in `backend-kafka-rules`. If the card does not include the event structs or the consumer table entry, read `services/core/docs/KAFKA.md`. For the service layout, read `services/core/docs/ARCHITECTURE.md`.

## Steps

1. Put the event type constants and structs in `internal/<feature>/events/events.go`.
2. Write a `workers.EventProcessor` in the feature package. Give it its own narrow store and client interfaces. Follow the producer and worker conventions in `KAFKA.md`.
3. Add one `consumerSpec` entry to `specs` in `Initialize` in `internal/infra/bootstrap/bootstrap.go`. The "Adding a consumer" section of `KAFKA.md` shows the entry. The consumer table starts and stops every consumer, so change only the table, not `server.go` or `Cleanup`.
4. If the feature publishes events, build the producer through `d.NewProducer(cfg)`, which `platformbootstrap.Base` provides. Use the named profile that the card gives. Depend on `kafka.Publisher`, and declare no local publisher interface.
5. If a producer or processor already exists, read one in full as the style example. For the others, use the Language Server Protocol (LSP) tool. If LSP is not available, search with `rg`.
