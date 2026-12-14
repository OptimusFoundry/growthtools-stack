package metrics

import "github.com/google/uuid"

var (
	EventsReceived      = Def{Name: "lp_events_received_total", Kind: Counter, Unit: "1", Question: "Events arriving", Labels: []string{"connector", "connection", "type", "status"}}
	TimerLag            = Def{Name: "lp_timer_lag_seconds", Kind: Histogram, Unit: "s", Question: "Triggers", Labels: []string{"project"}}
	RunQueueWait        = Def{Name: "lp_run_queue_wait_seconds", Kind: Histogram, Unit: "s", Question: "Runs", Labels: []string{"reason"}}
	RunStartLatency     = Def{Name: "lp_run_start_latency_seconds", Kind: Histogram, Unit: "s", Question: "Runs", Labels: nil}
	TurnDuration        = Def{Name: "lp_turn_duration_seconds", Kind: Histogram, Unit: "s", Question: "Runs", Labels: []string{"model", "status"}}
	Runs                = Def{Name: "lp_runs", Kind: Gauge, Unit: "1", Question: "Runs", Labels: []string{"status"}}
	DeliveryLatency     = Def{Name: "lp_delivery_latency_seconds", Kind: Histogram, Unit: "s", Question: "Replies", Labels: []string{"connector"}}
	GatewayCallDuration = Def{Name: "lp_gateway_call_duration_seconds", Kind: Histogram, Unit: "s", Question: "Tooling", Labels: []string{"connector", "status"}}
	ModelCallLatency    = Def{Name: "lp_model_call_latency_seconds", Kind: Histogram, Unit: "s", Question: "Models", Labels: []string{"provider", "model", "status"}}
	OutboxUnpublished   = Def{Name: "lp_outbox_unpublished", Kind: Gauge, Unit: "1", Question: "Capacity and cost", Labels: nil}
)

func Account(id uuid.UUID) Label    { return IDLabel("account", id) }
func Project(id uuid.UUID) Label    { return IDLabel("project", id) }
func Connection(id uuid.UUID) Label { return IDLabel("connection", id) }

func Connector(s string) Label { return NewLabel("connector", s) }
func Model(s string) Label     { return NewLabel("model", s) }
func Status(s string) Label    { return NewLabel("status", s) }
func Reason(s string) Label    { return NewLabel("reason", s) }
func EventType(s string) Label { return NewLabel("type", s) }
func Route(s string) Label     { return NewLabel("route", s) }
func Method(s string) Label    { return NewLabel("method", s) }
func Provider(s string) Label  { return NewLabel("provider", s) }
