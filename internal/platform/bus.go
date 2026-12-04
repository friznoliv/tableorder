package platform

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/segmentio/kafka-go"
)

type Consumer func(context.Context, Event) error

type Bus struct {
	brokers []string
	writer  *kafka.Writer
	mu      sync.RWMutex
	local   map[string][]Consumer
}

func NewBus(brokers []string) *Bus {
	b := &Bus{brokers: brokers, local: map[string][]Consumer{}}
	if len(brokers) > 0 {
		b.writer = &kafka.Writer{
			Addr: kafka.TCP(brokers...), Balancer: &kafka.Hash{}, RequiredAcks: kafka.RequireAll,
			AllowAutoTopicCreation: true, BatchTimeout: 15 * time.Millisecond,
			WriteTimeout: 4 * time.Second, ReadTimeout: 4 * time.Second, MaxAttempts: 2,
		}
	}
	return b
}

func (b *Bus) Close() {
	if b.writer != nil {
		b.writer.Close()
	}
}

func (b *Bus) Publish(ctx context.Context, event Event) error {
	if b.writer != nil {
		raw, err := json.Marshal(event)
		if err != nil {
			return err
		}
		return b.writer.WriteMessages(ctx, kafka.Message{Topic: event.Topic, Key: []byte(event.Key), Value: raw})
	}
	b.mu.RLock()
	consumers := append([]Consumer(nil), b.local[event.Topic]...)
	b.mu.RUnlock()
	for _, consume := range consumers {
		if err := consume(ctx, event); err != nil {
			return err
		}
	}
	return nil
}

func (b *Bus) Subscribe(ctx context.Context, service string, topics []string, consume Consumer) {
	if len(topics) == 0 {
		return
	}
	if b.writer == nil {
		b.mu.Lock()
		defer b.mu.Unlock()
		for _, topic := range topics {
			b.local[topic] = append(b.local[topic], consume)
		}
		return
	}

	// A consumer per topic avoids blocking processing of healthy streams.
	for _, topic := range topics {
		go b.consumeKafka(ctx, service, topic, consume)
	}
}

func (b *Bus) consumeKafka(ctx context.Context, service, topic string, consume Consumer) {
	// Joining before topic creation can leave a group with an empty assignment.
	for !b.topicReady(ctx, topic) {
		if !Until(ctx, 600*time.Millisecond) {
			return
		}
	}
	reader := kafka.NewReader(kafka.ReaderConfig{
		Brokers: b.brokers, Topic: topic, GroupID: "tableorder-" + service + "-" + topic,
		MinBytes: 1, MaxBytes: 4 << 20, MaxWait: 200 * time.Millisecond,
		StartOffset: kafka.FirstOffset, WatchPartitionChanges: true, PartitionWatchInterval: 2 * time.Second,
	})
	defer reader.Close()
	for ctx.Err() == nil {
		message, err := reader.FetchMessage(ctx)
		if err != nil {
			if Until(ctx, time.Second) {
				slog.Warn("kafka fetch", "service", service, "topic", topic, "error", err)
			}
			continue
		}
		if !b.handleKafka(ctx, service, topic, message, consume) {
			return
		}
		for {
			if err := reader.CommitMessages(ctx, message); err == nil {
				break
			}
			if !Until(ctx, time.Second) {
				return
			}
		}
	}
}

func (b *Bus) topicReady(ctx context.Context, topic string) bool {
	for _, address := range b.brokers {
		deadline, cancel := context.WithTimeout(ctx, 2*time.Second)
		conn, err := kafka.DialContext(deadline, "tcp", address)
		if err == nil {
			_ = conn.SetDeadline(time.Now().Add(2 * time.Second))
			partitions, err := conn.ReadPartitions(topic)
			conn.Close()
			cancel()
			if err == nil && len(partitions) > 0 {
				for _, partition := range partitions {
					if partition.Leader.ID >= 0 && partition.Leader.Host != "" {
						return true
					}
				}
			}
			continue
		}
		cancel()
	}
	return false
}

func (b *Bus) handleKafka(ctx context.Context, service, topic string, message kafka.Message, consume Consumer) bool {
	var event Event
	err := json.Unmarshal(message.Value, &event)
	if err == nil {
		if event.ID == "" || event.Type == "" {
			err = fmt.Errorf("event id or type missing")
		} else {
			for attempt := 0; attempt < 8; attempt++ {
				err = consume(ctx, event)
				if err == nil {
					return true
				}
				if !Until(ctx, time.Duration(attempt+1)*250*time.Millisecond) {
					return false
				}
			}
		}
	}
	slog.Error("event sent to dead letter topic", "topic", topic, "service", service, "error", err)
	failed := NewEvent(topic+".dlq", "event.rejected", string(message.Key),
		map[string]any{"service": service, "event_id": event.ID, "payload": message.Value})
	for ctx.Err() == nil {
		if b.Publish(ctx, failed) == nil {
			return true
		}
		if !Until(ctx, time.Second) {
			return false
		}
	}
	return false
}
