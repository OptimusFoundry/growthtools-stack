package kafka

import "time"

type TopicSpec struct {
	Name            string
	Partitions      int
	Retention       time.Duration
	MaxMessageBytes int // 0 = broker default
}
