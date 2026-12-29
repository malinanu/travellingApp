package events

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"hash/fnv"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"time"
)

const (
	apiKeyProduce     int16 = 0
	apiKeyFetch       int16 = 1
	apiKeyListOffsets int16 = 2
	apiKeyMetadata    int16 = 3

	offsetEarliest int64 = -2
	offsetLatest   int64 = -1
)

var crc32cTable = crc32.MakeTable(crc32.Castagnoli)

// Record represents a single message consumed from a Kafka/Redpanda topic.
type Record struct {
	Topic     string
	Partition int32
	Offset    int64
	Timestamp time.Time
	Key       []byte
	Value     []byte
}

// KafkaPublisher publishes records to a Kafka-compatible broker (e.g. Redpanda)
// using the standard Kafka binary wire protocol (Metadata v4 + Produce v3).
type KafkaPublisher struct {
	cfg    Config
	corrID atomic.Int32

	mu         sync.Mutex
	conn       net.Conn
	brokerIdx  int
	partitions map[string]int32
}

func newKafkaPublisher(cfg Config) *KafkaPublisher {
	return &KafkaPublisher{
		cfg:        cfg,
		partitions: make(map[string]int32),
	}
}

func (p *KafkaPublisher) Close() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.conn != nil {
		err := p.conn.Close()
		p.conn = nil
		return err
	}
	return nil
}

func (p *KafkaPublisher) Publish(ctx context.Context, topic, key string, value []byte) error {
	if topic == "" {
		return errors.New("events: topic is required")
	}
	p.mu.Lock()
	defer p.mu.Unlock()

	numParts, err := p.ensureTopicPartitions(ctx, topic)
	if err != nil {
		p.resetConn()
		return fmt.Errorf("events: publish to %s: read partitions: %w", topic, err)
	}
	part := partitionForKey(key, numParts)

	batch := encodeRecordBatch(time.Now().UnixMilli(), []byte(key), value)
	req := encodeProduceRequest(p.corrID.Add(1), p.cfg.ClientID, topic, part, batch)
	resp, err := p.roundTrip(ctx, req)
	if err != nil {
		p.resetConn()
		return fmt.Errorf("events: publish to %s[%d]: %w", topic, part, err)
	}
	if err := decodeProduceResponse(resp, topic, part); err != nil {
		return fmt.Errorf("events: publish to %s[%d]: %w", topic, part, err)
	}
	return nil
}

func (p *KafkaPublisher) ensureTopicPartitions(ctx context.Context, topic string) (int32, error) {
	if n, ok := p.partitions[topic]; ok && n > 0 {
		return n, nil
	}
	req := encodeMetadataRequest(p.corrID.Add(1), p.cfg.ClientID, []string{topic}, true)
	resp, err := p.roundTrip(ctx, req)
	if err != nil {
		return 0, err
	}
	parts, err := decodeMetadataResponse(resp, topic)
	if err != nil {
		return 0, err
	}
	if parts <= 0 {
		return 0, fmt.Errorf("events: topic %q has %d partitions", topic, parts)
	}
	p.partitions[topic] = parts
	return parts, nil
}

func (p *KafkaPublisher) resetConn() {
	if p.conn != nil {
		_ = p.conn.Close()
		p.conn = nil
	}
	p.partitions = make(map[string]int32)
}

func (p *KafkaPublisher) dial(ctx context.Context) (net.Conn, error) {
	if p.conn != nil {
		return p.conn, nil
	}
	var lastErr error
	for i := 0; i < len(p.cfg.Brokers); i++ {
		idx := (p.brokerIdx + i) % len(p.cfg.Brokers)
		addr := p.cfg.Brokers[idx]
		d := net.Dialer{Timeout: p.cfg.DialTimeout}
		c, err := d.DialContext(ctx, "tcp", addr)
		if err == nil {
			p.conn = c
			p.brokerIdx = idx
			return c, nil
		}
		lastErr = err
	}
	return nil, fmt.Errorf("events: connect to brokers %v: %w", p.cfg.Brokers, lastErr)
}

func (p *KafkaPublisher) roundTrip(ctx context.Context, frame []byte) ([]byte, error) {
	c, err := p.dial(ctx)
	if err != nil {
		return nil, err
	}
	deadline := time.Now().Add(p.cfg.RequestTimeout)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	_ = c.SetDeadline(deadline)
	if err := writeAll(c, frame); err != nil {
		return nil, fmt.Errorf("events: write request: %w", err)
	}
	return readFrame(c)
}

// KafkaConsumer is a lightweight Kafka/Redpanda consumer for standalone
// services subscribing to spotto.* topics.
type KafkaConsumer struct {
	cfg      Config
	topics   []string
	earliest bool
	corrID   atomic.Int32

	mu      sync.Mutex
	conn    net.Conn
	offsets map[string]map[int32]int64
}

// NewConsumer creates a KafkaConsumer subscribed to the given topics.
// If fromBeginning is true, new partitions start at the earliest offset;
// otherwise they start at the latest offset.
func NewConsumer(cfg Config, topics []string, fromBeginning bool) (*KafkaConsumer, error) {
	cfg = cfg.withDefaults()
	if len(cfg.Brokers) == 0 {
		return nil, errors.New("events: at least one broker is required")
	}
	if len(topics) == 0 {
		return nil, errors.New("events: at least one topic is required")
	}
	return &KafkaConsumer{
		cfg:      cfg,
		topics:   topics,
		earliest: fromBeginning,
		offsets:  make(map[string]map[int32]int64),
	}, nil
}

func (c *KafkaConsumer) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.conn != nil {
		err := c.conn.Close()
		c.conn = nil
		return err
	}
	return nil
}

// Poll fetches available records across all subscribed topics.
func (c *KafkaConsumer) Poll(ctx context.Context) ([]Record, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if err := c.ensureOffsets(ctx); err != nil {
		c.resetConn()
		return nil, fmt.Errorf("events: poll %v: read offsets: %w", c.topics, err)
	}
	if len(c.offsets) == 0 {
		return nil, nil
	}

	req := encodeFetchRequest(c.corrID.Add(1), c.cfg.ClientID, 500, c.offsets)
	resp, err := c.roundTrip(ctx, req)
	if err != nil {
		c.resetConn()
		return nil, fmt.Errorf("events: poll %v: fetch: %w", c.topics, err)
	}
	recs, nextOffsets, err := decodeFetchResponse(resp)
	if err != nil {
		return nil, fmt.Errorf("events: poll %v: decode fetch response: %w", c.topics, err)
	}
	for topic, parts := range nextOffsets {
		if c.offsets[topic] == nil {
			c.offsets[topic] = make(map[int32]int64)
		}
		for part, off := range parts {
			if off > c.offsets[topic][part] {
				c.offsets[topic][part] = off
			}
		}
	}
	return recs, nil
}

func (c *KafkaConsumer) ensureOffsets(ctx context.Context) error {
	missing := make(map[string][]int32)
	for _, topic := range c.topics {
		if len(c.offsets[topic]) > 0 {
			continue
		}
		req := encodeMetadataRequest(c.corrID.Add(1), c.cfg.ClientID, []string{topic}, true)
		resp, err := c.roundTrip(ctx, req)
		if err != nil {
			return err
		}
		n, err := decodeMetadataResponse(resp, topic)
		if err != nil || n <= 0 {
			continue
		}
		for p := int32(0); p < n; p++ {
			missing[topic] = append(missing[topic], p)
		}
	}
	if len(missing) == 0 {
		return nil
	}
	ts := offsetLatest
	if c.earliest {
		ts = offsetEarliest
	}
	req := encodeListOffsetsRequest(c.corrID.Add(1), c.cfg.ClientID, missing, ts)
	resp, err := c.roundTrip(ctx, req)
	if err != nil {
		return err
	}
	offs, err := decodeListOffsetsResponse(resp)
	if err != nil {
		return err
	}
	for topic, parts := range offs {
		if c.offsets[topic] == nil {
			c.offsets[topic] = make(map[int32]int64)
		}
		for part, off := range parts {
			c.offsets[topic][part] = off
		}
	}
	return nil
}

func (c *KafkaConsumer) resetConn() {
	if c.conn != nil {
		_ = c.conn.Close()
		c.conn = nil
	}
}

func (c *KafkaConsumer) roundTrip(ctx context.Context, frame []byte) ([]byte, error) {
	if c.conn == nil {
		var lastErr error
		for _, addr := range c.cfg.Brokers {
			d := net.Dialer{Timeout: c.cfg.DialTimeout}
			conn, err := d.DialContext(ctx, "tcp", addr)
			if err == nil {
				c.conn = conn
				break
			}
			lastErr = err
		}
		if c.conn == nil {
			return nil, fmt.Errorf("events: connect to brokers %v: %w", c.cfg.Brokers, lastErr)
		}
	}
	deadline := time.Now().Add(c.cfg.RequestTimeout)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	_ = c.conn.SetDeadline(deadline)
	if err := writeAll(c.conn, frame); err != nil {
		return nil, fmt.Errorf("events: write request: %w", err)
	}
	return readFrame(c.conn)
}

func partitionForKey(key string, numPartitions int32) int32 {
	if numPartitions <= 1 || key == "" {
		return 0
	}
	h := fnv.New32a()
	_, _ = h.Write([]byte(key))
	return int32(h.Sum32() % uint32(numPartitions))
}

// ---- Wire protocol encoding / decoding ----

type wireWriter struct {
	buf []byte
}

func newWireWriter(apiKey, apiVersion int16, corrID int32, clientID string) *wireWriter {
	w := &wireWriter{buf: make([]byte, 4, 256)} // reserve 4 bytes for frame length
	w.int16(apiKey)
	w.int16(apiVersion)
	w.int32(corrID)
	w.nullableString(&clientID)
	return w
}

func (w *wireWriter) frame() []byte {
	binary.BigEndian.PutUint32(w.buf[:4], uint32(len(w.buf)-4))
	return w.buf
}

func (w *wireWriter) int8(v int8)      { w.buf = append(w.buf, byte(v)) }
func (w *wireWriter) bool(v bool)      { if v { w.buf = append(w.buf, 1) } else { w.buf = append(w.buf, 0) } }
func (w *wireWriter) int16(v int16)    { w.buf = binary.BigEndian.AppendUint16(w.buf, uint16(v)) }
func (w *wireWriter) int32(v int32)    { w.buf = binary.BigEndian.AppendUint32(w.buf, uint32(v)) }
func (w *wireWriter) int64(v int64)    { w.buf = binary.BigEndian.AppendUint64(w.buf, uint64(v)) }
func (w *wireWriter) string(s string)  { w.int16(int16(len(s))); w.buf = append(w.buf, s...) }
func (w *wireWriter) nullableString(s *string) {
	if s == nil {
		w.int16(-1)
		return
	}
	w.string(*s)
}
func (w *wireWriter) nullableBytes(b []byte) {
	if b == nil {
		w.int32(-1)
		return
	}
	w.int32(int32(len(b)))
	w.buf = append(w.buf, b...)
}

type wireReader struct {
	b   []byte
	pos int
}

func (r *wireReader) rem() int { return len(r.b) - r.pos }
func (r *wireReader) int8() (int8, error) {
	if r.rem() < 1 {
		return 0, io.ErrUnexpectedEOF
	}
	v := int8(r.b[r.pos])
	r.pos++
	return v, nil
}
func (r *wireReader) bool() (bool, error) {
	v, err := r.int8()
	return v != 0, err
}
func (r *wireReader) int16() (int16, error) {
	if r.rem() < 2 {
		return 0, io.ErrUnexpectedEOF
	}
	v := int16(binary.BigEndian.Uint16(r.b[r.pos : r.pos+2]))
	r.pos += 2
	return v, nil
}
func (r *wireReader) int32() (int32, error) {
	if r.rem() < 4 {
		return 0, io.ErrUnexpectedEOF
	}
	v := int32(binary.BigEndian.Uint32(r.b[r.pos : r.pos+4]))
	r.pos += 4
	return v, nil
}
func (r *wireReader) int64() (int64, error) {
	if r.rem() < 8 {
		return 0, io.ErrUnexpectedEOF
	}
	v := int64(binary.BigEndian.Uint64(r.b[r.pos : r.pos+8]))
	r.pos += 8
	return v, nil
}
func (r *wireReader) string() (string, error) {
	n, err := r.int16()
	if err != nil {
		return "", err
	}
	if n < 0 {
		return "", nil
	}
	if r.rem() < int(n) {
		return "", io.ErrUnexpectedEOF
	}
	s := string(r.b[r.pos : r.pos+int(n)])
	r.pos += int(n)
	return s, nil
}
func (r *wireReader) nullableString() (*string, error) {
	n, err := r.int16()
	if err != nil {
		return nil, err
	}
	if n < 0 {
		return nil, nil
	}
	if r.rem() < int(n) {
		return nil, io.ErrUnexpectedEOF
	}
	s := string(r.b[r.pos : r.pos+int(n)])
	r.pos += int(n)
	return &s, nil
}
func (r *wireReader) nullableBytes() ([]byte, error) {
	n, err := r.int32()
	if err != nil {
		return nil, err
	}
	if n < 0 {
		return nil, nil
	}
	if r.rem() < int(n) {
		return nil, io.ErrUnexpectedEOF
	}
	out := make([]byte, int(n))
	copy(out, r.b[r.pos:r.pos+int(n)])
	r.pos += int(n)
	return out, nil
}

func appendVarint(b []byte, v int64) []byte {
	return binary.AppendVarint(b, v)
}

func readVarint(b []byte, pos int) (int64, int, error) {
	v, n := binary.Varint(b[pos:])
	if n <= 0 {
		return 0, pos, io.ErrUnexpectedEOF
	}
	return v, pos + n, nil
}

func encodeRecordBatch(tsMillis int64, key, value []byte) []byte {
	var rec []byte
	rec = append(rec, 0)                  // attributes
	rec = appendVarint(rec, 0)            // timestampDelta
	rec = appendVarint(rec, 0)            // offsetDelta
	if key == nil {
		rec = appendVarint(rec, -1)
	} else {
		rec = appendVarint(rec, int64(len(key)))
		rec = append(rec, key...)
	}
	if value == nil {
		rec = appendVarint(rec, -1)
	} else {
		rec = appendVarint(rec, int64(len(value)))
		rec = append(rec, value...)
	}
	rec = appendVarint(rec, 0) // headersCount

	var recFramed []byte
	recFramed = appendVarint(recFramed, int64(len(rec)))
	recFramed = append(recFramed, rec...)

	// Body after CRC (attributes through records)
	body := make([]byte, 0, 40+len(recFramed))
	body = binary.BigEndian.AppendUint16(body, 0)                         // attributes
	body = binary.BigEndian.AppendUint32(body, 0)                         // lastOffsetDelta
	body = binary.BigEndian.AppendUint64(body, uint64(tsMillis))          // baseTimestamp
	body = binary.BigEndian.AppendUint64(body, uint64(tsMillis))          // maxTimestamp
	body = binary.BigEndian.AppendUint64(body, ^uint64(0))                // producerId (-1)
	body = binary.BigEndian.AppendUint16(body, ^uint16(0))                // producerEpoch (-1)
	body = binary.BigEndian.AppendUint32(body, ^uint32(0))                // baseSequence (-1)
	body = binary.BigEndian.AppendUint32(body, 1)                         // recordsCount
	body = append(body, recFramed...)

	crc := crc32.Checksum(body, crc32cTable)
	batchLen := int32(4 + 1 + 4 + len(body)) // partitionLeaderEpoch + magic + crc + body

	out := make([]byte, 0, 12+int(batchLen))
	out = binary.BigEndian.AppendUint64(out, 0)                  // baseOffset
	out = binary.BigEndian.AppendUint32(out, uint32(batchLen))   // batchLength
	out = binary.BigEndian.AppendUint32(out, 0)                  // partitionLeaderEpoch
	out = append(out, 2)                                         // magic = 2
	out = binary.BigEndian.AppendUint32(out, crc)                // crc
	out = append(out, body...)
	return out
}

func decodeRecordBatches(topic string, partition int32, raw []byte) ([]Record, int64, error) {
	var records []Record
	var nextOffset int64
	pos := 0
	for pos+12 <= len(raw) {
		baseOffset := int64(binary.BigEndian.Uint64(raw[pos : pos+8]))
		batchLen := int(int32(binary.BigEndian.Uint32(raw[pos+8 : pos+12])))
		pos += 12
		if batchLen <= 0 || pos+batchLen > len(raw) {
			break
		}
		batch := raw[pos : pos+batchLen]
		pos += batchLen
		if len(batch) < 49 {
			continue
		}
		magic := batch[4]
		if magic != 2 {
			continue
		}
		baseTS := int64(binary.BigEndian.Uint64(batch[15:23]))
		count := int(int32(binary.BigEndian.Uint32(batch[45:49])))
		rpos := 49
		for i := 0; i < count && rpos < len(batch); i++ {
			recLen, np, err := readVarint(batch, rpos)
			if err != nil || recLen < 0 || np+int(recLen) > len(batch) {
				break
			}
			rpos = np
			end := rpos + int(recLen)
			rpos++ // attributes
			tsDelta, np, err := readVarint(batch, rpos)
			if err != nil {
				break
			}
			offDelta, np, err := readVarint(batch, np)
			if err != nil {
				break
			}
			keyLen, np, err := readVarint(batch, np)
			if err != nil {
				break
			}
			var key []byte
			if keyLen > 0 {
				if np+int(keyLen) > end {
					break
				}
				key = make([]byte, int(keyLen))
				copy(key, batch[np:np+int(keyLen)])
				np += int(keyLen)
			}
			valLen, np, err := readVarint(batch, np)
			if err != nil {
				break
			}
			var val []byte
			if valLen > 0 {
				if np+int(valLen) > end {
					break
				}
				val = make([]byte, int(valLen))
				copy(val, batch[np:np+int(valLen)])
			}
			rpos = end
			off := baseOffset + offDelta
			if off+1 > nextOffset {
				nextOffset = off + 1
			}
			records = append(records, Record{
				Topic:     topic,
				Partition: partition,
				Offset:    off,
				Timestamp: time.UnixMilli(baseTS + tsDelta).UTC(),
				Key:       key,
				Value:     val,
			})
		}
	}
	return records, nextOffset, nil
}

func encodeMetadataRequest(corrID int32, clientID string, topics []string, allowAutoCreate bool) []byte {
	w := newWireWriter(apiKeyMetadata, 4, corrID, clientID)
	w.int32(int32(len(topics)))
	for _, t := range topics {
		w.string(t)
	}
	w.bool(allowAutoCreate)
	return w.frame()
}

func decodeMetadataResponse(resp []byte, targetTopic string) (int32, error) {
	r := &wireReader{b: resp}
	if _, err := r.int32(); err != nil { // correlation_id
		return 0, err
	}
	if _, err := r.int32(); err != nil { // throttle_time_ms
		return 0, err
	}
	brokerCount, err := r.int32()
	if err != nil {
		return 0, err
	}
	for i := int32(0); i < brokerCount; i++ {
		if _, err := r.int32(); err != nil { // node_id
			return 0, err
		}
		if _, err := r.string(); err != nil { // host
			return 0, err
		}
		if _, err := r.int32(); err != nil { // port
			return 0, err
		}
		if _, err := r.nullableString(); err != nil { // rack
			return 0, err
		}
	}
	if _, err := r.nullableString(); err != nil { // cluster_id
		return 0, err
	}
	if _, err := r.int32(); err != nil { // controller_id
		return 0, err
	}
	topicCount, err := r.int32()
	if err != nil {
		return 0, err
	}
	for i := int32(0); i < topicCount; i++ {
		errCode, err := r.int16()
		if err != nil {
			return 0, err
		}
		name, err := r.string()
		if err != nil {
			return 0, err
		}
		if _, err := r.bool(); err != nil { // is_internal
			return 0, err
		}
		partCount, err := r.int32()
		if err != nil {
			return 0, err
		}
		for j := int32(0); j < partCount; j++ {
			if _, err := r.int16(); err != nil { // error_code
				return 0, err
			}
			if _, err := r.int32(); err != nil { // partition_index
				return 0, err
			}
			if _, err := r.int32(); err != nil { // leader_id
				return 0, err
			}
			repCount, err := r.int32()
			if err != nil {
				return 0, err
			}
			for k := int32(0); k < repCount; k++ {
				if _, err := r.int32(); err != nil {
					return 0, err
				}
			}
			isrCount, err := r.int32()
			if err != nil {
				return 0, err
			}
			for k := int32(0); k < isrCount; k++ {
				if _, err := r.int32(); err != nil {
					return 0, err
				}
			}
		}
		if name == targetTopic {
			if errCode != 0 {
				return 0, fmt.Errorf("events: metadata error %d for topic %q", errCode, targetTopic)
			}
			return partCount, nil
		}
	}
	return 0, fmt.Errorf("events: topic %q not found in metadata", targetTopic)
}

func encodeProduceRequest(corrID int32, clientID, topic string, partition int32, recordBatch []byte) []byte {
	w := newWireWriter(apiKeyProduce, 3, corrID, clientID)
	w.nullableString(nil) // transactional_id
	w.int16(1)            // acks = leader
	w.int32(5000)         // timeout_ms
	w.int32(1)            // topic_data count
	w.string(topic)
	w.int32(1) // partition_data count
	w.int32(partition)
	w.nullableBytes(recordBatch)
	return w.frame()
}

func decodeProduceResponse(resp []byte, topic string, partition int32) error {
	r := &wireReader{b: resp}
	if _, err := r.int32(); err != nil { // correlation_id
		return err
	}
	topicCount, err := r.int32()
	if err != nil {
		return err
	}
	for i := int32(0); i < topicCount; i++ {
		name, err := r.string()
		if err != nil {
			return err
		}
		partCount, err := r.int32()
		if err != nil {
			return err
		}
		for j := int32(0); j < partCount; j++ {
			idx, err := r.int32()
			if err != nil {
				return err
			}
			errCode, err := r.int16()
			if err != nil {
				return err
			}
			if _, err := r.int64(); err != nil { // base_offset
				return err
			}
			if _, err := r.int64(); err != nil { // log_append_time_ms
				return err
			}
			if name == topic && idx == partition && errCode != 0 {
				return fmt.Errorf("events: produce error %d for %s[%d]", errCode, topic, partition)
			}
		}
	}
	return nil
}

func encodeListOffsetsRequest(corrID int32, clientID string, topics map[string][]int32, timestamp int64) []byte {
	w := newWireWriter(apiKeyListOffsets, 2, corrID, clientID)
	w.int32(-1) // replica_id
	w.int8(0)   // isolation_level
	w.int32(int32(len(topics)))
	for topic, parts := range topics {
		w.string(topic)
		w.int32(int32(len(parts)))
		for _, p := range parts {
			w.int32(p)
			w.int64(timestamp)
		}
	}
	return w.frame()
}

func decodeListOffsetsResponse(resp []byte) (map[string]map[int32]int64, error) {
	r := &wireReader{b: resp}
	if _, err := r.int32(); err != nil { // correlation_id
		return nil, err
	}
	if _, err := r.int32(); err != nil { // throttle_time_ms
		return nil, err
	}
	topicCount, err := r.int32()
	if err != nil {
		return nil, err
	}
	out := make(map[string]map[int32]int64)
	for i := int32(0); i < topicCount; i++ {
		name, err := r.string()
		if err != nil {
			return nil, err
		}
		partCount, err := r.int32()
		if err != nil {
			return nil, err
		}
		out[name] = make(map[int32]int64)
		for j := int32(0); j < partCount; j++ {
			idx, err := r.int32()
			if err != nil {
				return nil, err
			}
			errCode, err := r.int16()
			if err != nil {
				return nil, err
			}
			if _, err := r.int64(); err != nil { // timestamp
				return nil, err
			}
			off, err := r.int64()
			if err != nil {
				return nil, err
			}
			if errCode == 0 {
				out[name][idx] = off
			}
		}
	}
	return out, nil
}

func encodeFetchRequest(corrID int32, clientID string, maxWaitMs int32, offsets map[string]map[int32]int64) []byte {
	w := newWireWriter(apiKeyFetch, 4, corrID, clientID)
	w.int32(-1)        // replica_id
	w.int32(maxWaitMs) // max_wait_ms
	w.int32(1)         // min_bytes
	w.int32(1048576)   // max_bytes
	w.int8(0)          // isolation_level
	w.int32(int32(len(offsets)))
	for topic, parts := range offsets {
		w.string(topic)
		w.int32(int32(len(parts)))
		for part, off := range parts {
			w.int32(part)
			w.int64(off)
			w.int32(1048576) // partition_max_bytes
		}
	}
	return w.frame()
}

func decodeFetchResponse(resp []byte) ([]Record, map[string]map[int32]int64, error) {
	r := &wireReader{b: resp}
	if _, err := r.int32(); err != nil { // correlation_id
		return nil, nil, err
	}
	if _, err := r.int32(); err != nil { // throttle_time_ms
		return nil, nil, err
	}
	topicCount, err := r.int32()
	if err != nil {
		return nil, nil, err
	}
	var all []Record
	nextOffsets := make(map[string]map[int32]int64)
	for i := int32(0); i < topicCount; i++ {
		topic, err := r.string()
		if err != nil {
			return nil, nil, err
		}
		partCount, err := r.int32()
		if err != nil {
			return nil, nil, err
		}
		nextOffsets[topic] = make(map[int32]int64)
		for j := int32(0); j < partCount; j++ {
			part, err := r.int32()
			if err != nil {
				return nil, nil, err
			}
			errCode, err := r.int16()
			if err != nil {
				return nil, nil, err
			}
			if _, err := r.int64(); err != nil { // high_watermark
				return nil, nil, err
			}
			if _, err := r.int64(); err != nil { // last_stable_offset
				return nil, nil, err
			}
			abortedCount, err := r.int32()
			if err != nil {
				return nil, nil, err
			}
			for k := int32(0); k < abortedCount; k++ {
				if _, err := r.int64(); err != nil {
					return nil, nil, err
				}
				if _, err := r.int64(); err != nil {
					return nil, nil, err
				}
			}
			rawRecords, err := r.nullableBytes()
			if err != nil {
				return nil, nil, err
			}
			if errCode == 0 && len(rawRecords) > 0 {
				recs, nextOff, err := decodeRecordBatches(topic, part, rawRecords)
				if err != nil {
					return nil, nil, err
				}
				all = append(all, recs...)
				if nextOff > 0 {
					nextOffsets[topic][part] = nextOff
				}
			}
		}
	}
	return all, nextOffsets, nil
}

func writeAll(w io.Writer, data []byte) error {
	for len(data) > 0 {
		n, err := w.Write(data)
		if err != nil {
			return err
		}
		data = data[n:]
	}
	return nil
}

func readFrame(r io.Reader) ([]byte, error) {
	var lenBuf [4]byte
	if _, err := io.ReadFull(r, lenBuf[:]); err != nil {
		return nil, err
	}
	n := binary.BigEndian.Uint32(lenBuf[:])
	if n > 32*1024*1024 {
		return nil, fmt.Errorf("events: frame too large (%d bytes)", n)
	}
	buf := make([]byte, n)
	if _, err := io.ReadFull(r, buf); err != nil {
		return nil, err
	}
	return buf, nil
}
