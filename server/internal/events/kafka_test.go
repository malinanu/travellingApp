package events

import (
	"context"
	"encoding/binary"
	"hash/crc32"
	"io"
	"net"
	"sync"
	"testing"
	"time"
)

// mockKafkaBroker is an in-process TCP mock implementing Metadata(v4),
// Produce(v3), ListOffsets(v2), and Fetch(v4) for testing wire compatibility.
type mockKafkaBroker struct {
	ln net.Listener

	mu         sync.Mutex
	partitions map[string]int32
	log        map[string]map[int32][][]byte // topic -> partition -> raw RecordBatches
	produceErr int16
}

func startMockKafkaBroker(t *testing.T, topics map[string]int32) *mockKafkaBroker {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	b := &mockKafkaBroker{
		ln:         ln,
		partitions: topics,
		log:        make(map[string]map[int32][][]byte),
	}
	go b.serve()
	t.Cleanup(func() { _ = ln.Close() })
	return b
}

func (b *mockKafkaBroker) addr() string { return b.ln.Addr().String() }

func (b *mockKafkaBroker) serve() {
	for {
		conn, err := b.ln.Accept()
		if err != nil {
			return
		}
		go b.handleConn(conn)
	}
}

func (b *mockKafkaBroker) handleConn(conn net.Conn) {
	defer conn.Close()
	for {
		frame, err := readFrame(conn)
		if err != nil {
			return
		}
		r := &wireReader{b: frame}
		apiKey, err := r.int16()
		if err != nil {
			return
		}
		_, _ = r.int16() // apiVersion
		corrID, _ := r.int32()
		_, _ = r.nullableString() // clientID

		var body []byte
		switch apiKey {
		case apiKeyMetadata:
			body = b.handleMetadata(r, corrID)
		case apiKeyProduce:
			body = b.handleProduce(r, corrID)
		case apiKeyListOffsets:
			body = b.handleListOffsets(r, corrID)
		case apiKeyFetch:
			body = b.handleFetch(r, corrID)
		default:
			return
		}
		if err := writeAll(conn, body); err != nil && err != io.EOF {
			return
		}
	}
}

func (b *mockKafkaBroker) handleMetadata(r *wireReader, corrID int32) []byte {
	n, _ := r.int32()
	var reqTopics []string
	for i := int32(0); i < n; i++ {
		t, _ := r.string()
		reqTopics = append(reqTopics, t)
	}

	w := &wireWriter{buf: make([]byte, 4, 256)}
	w.int32(corrID)
	w.int32(0) // throttle_time_ms
	w.int32(1) // 1 broker
	w.int32(0) // node_id
	w.string("127.0.0.1")
	w.int32(9092)
	w.nullableString(nil) // rack
	w.nullableString(nil) // cluster_id
	w.int32(0)            // controller_id

	b.mu.Lock()
	defer b.mu.Unlock()
	w.int32(int32(len(reqTopics)))
	for _, t := range reqTopics {
		parts := b.partitions[t]
		if parts == 0 {
			parts = 1
			b.partitions[t] = 1
		}
		w.int16(0) // error_code
		w.string(t)
		w.bool(false) // is_internal
		w.int32(parts)
		for p := int32(0); p < parts; p++ {
			w.int16(0) // error_code
			w.int32(p) // partition_index
			w.int32(0) // leader_id
			w.int32(1) // replicas
			w.int32(0)
			w.int32(1) // isr
			w.int32(0)
		}
	}
	return w.frame()
}

func (b *mockKafkaBroker) handleProduce(r *wireReader, corrID int32) []byte {
	_, _ = r.nullableString() // transactional_id
	_, _ = r.int16()          // acks
	_, _ = r.int32()          // timeout_ms
	tc, _ := r.int32()

	w := &wireWriter{buf: make([]byte, 4, 128)}
	w.int32(corrID)
	w.int32(tc)

	b.mu.Lock()
	defer b.mu.Unlock()
	for i := int32(0); i < tc; i++ {
		topic, _ := r.string()
		pc, _ := r.int32()
		w.string(topic)
		w.int32(pc)
		if b.log[topic] == nil {
			b.log[topic] = make(map[int32][][]byte)
		}
		for j := int32(0); j < pc; j++ {
			part, _ := r.int32()
			batch, _ := r.nullableBytes()
			baseOff := int64(len(b.log[topic][part]))
			if b.produceErr == 0 && len(batch) >= 12 {
				// Patch baseOffset into stored batch so Fetch sees accurate offset.
				binary.BigEndian.PutUint64(batch[0:8], uint64(baseOff))
				b.log[topic][part] = append(b.log[topic][part], batch)
			}
			w.int32(part)
			w.int16(b.produceErr)
			w.int64(baseOff)
			w.int64(-1)
		}
	}
	w.int32(0) // throttle_time_ms
	return w.frame()
}

func (b *mockKafkaBroker) handleListOffsets(r *wireReader, corrID int32) []byte {
	_, _ = r.int32() // replica_id
	_, _ = r.int8()  // isolation_level
	tc, _ := r.int32()

	w := &wireWriter{buf: make([]byte, 4, 128)}
	w.int32(corrID)
	w.int32(0) // throttle_time_ms
	w.int32(tc)

	b.mu.Lock()
	defer b.mu.Unlock()
	for i := int32(0); i < tc; i++ {
		topic, _ := r.string()
		pc, _ := r.int32()
		w.string(topic)
		w.int32(pc)
		for j := int32(0); j < pc; j++ {
			part, _ := r.int32()
			ts, _ := r.int64()
			off := int64(0)
			if ts == offsetLatest {
				off = int64(len(b.log[topic][part]))
			}
			w.int32(part)
			w.int16(0)
			w.int64(-1)
			w.int64(off)
		}
	}
	return w.frame()
}

func (b *mockKafkaBroker) handleFetch(r *wireReader, corrID int32) []byte {
	_, _ = r.int32() // replica_id
	_, _ = r.int32() // max_wait_ms
	_, _ = r.int32() // min_bytes
	_, _ = r.int32() // max_bytes
	_, _ = r.int8()  // isolation_level
	tc, _ := r.int32()

	w := &wireWriter{buf: make([]byte, 4, 256)}
	w.int32(corrID)
	w.int32(0) // throttle_time_ms
	w.int32(tc)

	b.mu.Lock()
	defer b.mu.Unlock()
	for i := int32(0); i < tc; i++ {
		topic, _ := r.string()
		pc, _ := r.int32()
		w.string(topic)
		w.int32(pc)
		for j := int32(0); j < pc; j++ {
			part, _ := r.int32()
			fetchOff, _ := r.int64()
			_, _ = r.int32() // partition_max_bytes

			batches := b.log[topic][part]
			var raw []byte
			if fetchOff >= 0 && int(fetchOff) < len(batches) {
				for _, bt := range batches[fetchOff:] {
					raw = append(raw, bt...)
				}
			}
			w.int32(part)
			w.int16(0) // error_code
			w.int64(int64(len(batches)))
			w.int64(int64(len(batches)))
			w.int32(0) // aborted_transactions
			w.nullableBytes(raw)
		}
	}
	return w.frame()
}

func TestRecordBatchCRC32C(t *testing.T) {
	batch := encodeRecordBatch(1700000000000, []byte("bk_1"), []byte(`{"type":"booking.created"}`))
	// CRC is at bytes [17:21], computed over [21:]
	gotCRC := binary.BigEndian.Uint32(batch[17:21])
	wantCRC := crc32.Checksum(batch[21:], crc32cTable)
	if gotCRC != wantCRC {
		t.Fatalf("CRC mismatch: got %#x, want %#x", gotCRC, wantCRC)
	}
	recs, nextOff, err := decodeRecordBatches("spotto.bookings", 0, batch)
	if err != nil {
		t.Fatalf("decodeRecordBatches: %v", err)
	}
	if len(recs) != 1 || nextOff != 1 {
		t.Fatalf("got %d recs (nextOff=%d), want 1 (nextOff=1)", len(recs), nextOff)
	}
	if string(recs[0].Key) != "bk_1" || string(recs[0].Value) != `{"type":"booking.created"}` {
		t.Fatalf("unexpected decoded record: key=%q val=%q", recs[0].Key, recs[0].Value)
	}
}

func TestKafkaPublisherAndConsumer_RoundTrip(t *testing.T) {
	broker := startMockKafkaBroker(t, map[string]int32{
		"spotto.bookings": 3,
		"spotto.billing":  1,
	})

	pub := NewPublisher(Config{
		Brokers:        []string{broker.addr()},
		ClientID:       "test-pub",
		DialTimeout:    2 * time.Second,
		RequestTimeout: 2 * time.Second,
	})
	defer pub.Close()

	ctx := context.Background()
	if err := pub.Publish(ctx, "spotto.bookings", "bk_123", []byte(`{"event":"created"}`)); err != nil {
		t.Fatalf("Publish 1: %v", err)
	}
	if err := pub.Publish(ctx, "spotto.billing", "v_99", []byte(`{"event":"activated"}`)); err != nil {
		t.Fatalf("Publish 2: %v", err)
	}

	consumer, err := NewConsumer(Config{
		Brokers:        []string{broker.addr()},
		ClientID:       "test-sub",
		DialTimeout:    2 * time.Second,
		RequestTimeout: 2 * time.Second,
	}, []string{"spotto.bookings", "spotto.billing"}, true)
	if err != nil {
		t.Fatalf("NewConsumer: %v", err)
	}
	defer consumer.Close()

	recs, err := consumer.Poll(ctx)
	if err != nil {
		t.Fatalf("Poll: %v", err)
	}
	if len(recs) != 2 {
		t.Fatalf("got %d records, want 2", len(recs))
	}

	// Second poll with no new messages should return 0 records (offset advanced).
	recs2, err := consumer.Poll(ctx)
	if err != nil {
		t.Fatalf("Poll 2: %v", err)
	}
	if len(recs2) != 0 {
		t.Fatalf("expected 0 records on second poll, got %d", len(recs2))
	}
}

func TestKafkaPublisher_BrokerErrorPropagates(t *testing.T) {
	broker := startMockKafkaBroker(t, map[string]int32{"spotto.bookings": 1})
	broker.produceErr = 5 // LEADER_NOT_AVAILABLE

	pub := NewPublisher(Config{Brokers: []string{broker.addr()}})
	defer pub.Close()

	err := pub.Publish(context.Background(), "spotto.bookings", "k", []byte("v"))
	if err == nil {
		t.Fatal("expected error when broker returns error_code=5, got nil")
	}
}
