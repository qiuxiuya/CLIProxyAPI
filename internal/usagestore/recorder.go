package usagestore

import (
	"context"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	internallogging "github.com/router-for-me/CLIProxyAPI/v8/internal/logging"
	coreusage "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/usage"
	log "github.com/sirupsen/logrus"
)

const embeddedUsagePluginName = "embedded-usage-store"

const (
	recordBatchSize     = 200
	recordFlushInterval = 500 * time.Millisecond
	recordQueueBuffer   = 4096
)

// Status mirrors the historical Usage Service collector status contract so the
// embedded panel can display collector health without an external process.
type Status struct {
	Collector      string `json:"collector"`
	Upstream       string `json:"upstream"`
	Mode           string `json:"mode"`
	Transport      string `json:"transport"`
	Queue          string `json:"queue"`
	LastConsumedAt int64  `json:"lastConsumedAt"`
	LastInsertedAt int64  `json:"lastInsertedAt"`
	TotalInserted  int64  `json:"totalInserted"`
	TotalSkipped   int64  `json:"totalSkipped"`
	DeadLetters    int64  `json:"deadLetters"`
	LastError      string `json:"lastError,omitempty"`
}

// AuthSnapshot is the flattened credential metadata captured for an event so
// the monitoring UI can group usage by account without a live credential lookup.
type AuthSnapshot struct {
	Account      string
	Label        string
	FileName     string
	Provider     string
	ProjectID    string
	CapturedAtMS int64
}

// SnapshotResolver resolves credential metadata for an auth_index.
type SnapshotResolver func(authIndex string) (AuthSnapshot, bool)

// Recorder consumes usage records emitted by the proxy runtime and persists
// them into the embedded SQLite store. It replaces the external Usage Service
// collector that previously polled the CPA usage queue over HTTP/RESP.
//
// Records are buffered and written in batches by a dedicated goroutine so the
// shared usage dispatch loop is never blocked on SQLite I/O.
type Recorder struct {
	open     func() (*Store, error)
	snapshot SnapshotResolver
	enabled  atomic.Bool

	storeOnce sync.Once
	store     *Store
	storeErr  error

	mu     sync.Mutex
	status Status

	queueMu sync.Mutex
	queue   chan Event
	worker  sync.Once
}

var activeRecorder atomic.Pointer[Recorder]

func init() {
	coreusage.DefaultManager().RegisterNamed(embeddedUsagePluginName, &embeddedUsagePlugin{})
}

type embeddedUsagePlugin struct{}

func (*embeddedUsagePlugin) HandleUsage(ctx context.Context, record coreusage.Record) {
	recorder := activeRecorder.Load()
	if recorder == nil {
		return
	}
	recorder.Record(ctx, record)
}

// RegisterRecorder makes recorder the active destination for in-process usage
// records. Only one recorder is active at a time so repeated server creation in
// tests cannot accumulate consumers.
func RegisterRecorder(recorder *Recorder) {
	if recorder == nil {
		return
	}
	activeRecorder.Store(recorder)
}

// UnregisterRecorder clears recorder as the active destination when it matches.
func UnregisterRecorder(recorder *Recorder) {
	if recorder == nil {
		return
	}
	if activeRecorder.CompareAndSwap(recorder, nil) {
		recorder.Close()
	}
}

// NewRecorder constructs an embedded recorder whose store is opened lazily on
// first use.
func NewRecorder(open func() (*Store, error), snapshot SnapshotResolver) *Recorder {
	return &Recorder{
		open:     open,
		snapshot: snapshot,
		status: Status{
			Collector: "running",
			Mode:      "embedded",
			Transport: "subscribe",
			Queue:     "usage",
		},
	}
}

// SetEnabled toggles whether records are persisted. When disabled, incoming
// records are dropped without touching the store.
func (r *Recorder) SetEnabled(enabled bool) {
	if r == nil {
		return
	}
	r.enabled.Store(enabled)
	r.mu.Lock()
	if enabled {
		r.status.Collector = "running"
	} else {
		r.status.Collector = "stopped"
	}
	r.mu.Unlock()
}

// Enabled reports whether persistence is currently active.
func (r *Recorder) Enabled() bool {
	if r == nil {
		return false
	}
	return r.enabled.Load()
}

// Status returns a snapshot of collector health.
func (r *Recorder) Status() Status {
	if r == nil {
		return Status{}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.status
}

func (r *Recorder) setStatus(update func(*Status)) {
	r.mu.Lock()
	update(&r.status)
	r.mu.Unlock()
}

// Store returns the lazily opened store, or nil when unavailable.
func (r *Recorder) Store() *Store {
	if r == nil {
		return nil
	}
	return r.getStore()
}

func (r *Recorder) getStore() *Store {
	if r == nil {
		return nil
	}
	r.storeOnce.Do(func() {
		if r.open == nil {
			return
		}
		store, errOpen := r.open()
		if errOpen != nil {
			r.storeErr = errOpen
			log.WithError(errOpen).Warn("embedded usage store unavailable")
			return
		}
		r.store = store
	})
	return r.store
}

// Close stops the batch worker and closes the underlying store.
func (r *Recorder) Close() {
	if r == nil {
		return
	}
	r.queueMu.Lock()
	queue := r.queue
	r.queue = nil
	r.queueMu.Unlock()
	if queue != nil {
		close(queue)
	}
	r.mu.Lock()
	r.status.Collector = "stopped"
	r.mu.Unlock()
	if r.store != nil {
		if errClose := r.store.Close(); errClose != nil {
			log.WithError(errClose).Debug("failed to close embedded usage store")
		}
	}
}

// Record enqueues one in-process usage record for asynchronous persistence.
// The store is opened lazily on the worker goroutine so this call never blocks
// the shared usage dispatch loop.
func (r *Recorder) Record(ctx context.Context, record coreusage.Record) {
	if r == nil || !r.Enabled() || record.Fail.StateOnly || r.open == nil {
		return
	}
	event := EventFromRecord(ctx, record, r.snapshot)
	if event.EventHash == "" {
		return
	}
	r.enqueue(event)
}

func (r *Recorder) enqueue(event Event) {
	r.queueMu.Lock()
	queue := r.queue
	if queue == nil {
		queue = make(chan Event, recordQueueBuffer)
		r.queue = queue
		r.queueMu.Unlock()
		r.worker.Do(func() { go r.runWorker(queue) })
	} else {
		r.queueMu.Unlock()
	}
	select {
	case queue <- event:
	default:
		// Drop under extreme backpressure rather than blocking the dispatch loop.
		r.setStatus(func(status *Status) {
			status.TotalSkipped++
		})
	}
}

func (r *Recorder) runWorker(queue <-chan Event) {
	batch := make([]Event, 0, recordBatchSize)
	ticker := time.NewTicker(recordFlushInterval)
	defer ticker.Stop()

	flush := func() {
		if len(batch) == 0 {
			return
		}
		store := r.getStore()
		if store == nil {
			batch = batch[:0]
			return
		}
		result, errInsert := store.InsertEvents(context.Background(), batch)
		if errInsert != nil {
			r.setStatus(func(status *Status) {
				status.LastError = errInsert.Error()
			})
			log.WithError(errInsert).Warn("embedded usage recorder failed to persist events")
			batch = batch[:0]
			return
		}
		now := time.Now().UnixMilli()
		r.setStatus(func(status *Status) {
			status.LastConsumedAt = now
			status.LastInsertedAt = now
			status.TotalInserted += int64(result.Inserted)
			status.TotalSkipped += int64(result.Skipped)
		})
		batch = batch[:0]
	}

	for {
		select {
		case event, ok := <-queue:
			if !ok {
				flush()
				return
			}
			batch = append(batch, event)
			if len(batch) >= recordBatchSize {
				flush()
			}
		case <-ticker.C:
			flush()
		}
	}
}

// EventFromRecord converts a core usage record into a persistable Event.
func EventFromRecord(ctx context.Context, record coreusage.Record, snapshot SnapshotResolver) Event {
	timestamp := record.RequestedAt
	if timestamp.IsZero() {
		timestamp = time.Now()
	}
	provider := strings.TrimSpace(record.Provider)
	if provider == "" {
		provider = "unknown"
	}
	model := strings.TrimSpace(record.Model)
	if model == "" {
		model = "unknown"
	}
	alias := strings.TrimSpace(record.Alias)
	if alias == "" {
		alias = model
	}
	authIndex := strings.TrimSpace(record.AuthIndex)
	endpoint := strings.TrimSpace(internallogging.GetEndpoint(ctx))
	if endpoint == "" {
		endpoint = "-"
	}
	method, path := parseEndpoint(endpoint)

	detail := coreusage.EnsureTokenBreakdownForProvider(record.Detail, provider, record.ExecutorType)
	cachedTokens := detail.CachedTokens
	if cachedTokens == 0 {
		cachedTokens = detail.CacheReadTokens
	}
	cacheTokens := detail.CacheCreationTokens
	totalTokens := detail.TotalTokens
	if totalTokens == 0 {
		totalTokens = detail.TokenBreakdown.TotalTokens
	}
	if totalTokens <= 0 {
		totalTokens = detail.InputTokens + detail.OutputTokens + detail.ReasoningTokens + maxInt64(cachedTokens, cacheTokens)
	}
	rawSource := strings.TrimSpace(record.Source)
	apiKey := strings.TrimSpace(record.APIKey)

	event := Event{
		RequestID:       strings.TrimSpace(record.RequestID),
		TimestampMS:     timestamp.UnixMilli(),
		Timestamp:       timestamp.UTC().Format(time.RFC3339Nano),
		Provider:        provider,
		Model:           alias,
		RequestedModel:  alias,
		ResolvedModel:   model,
		Endpoint:        endpoint,
		Method:          method,
		Path:            path,
		AuthType:        strings.TrimSpace(record.AuthType),
		AuthIndex:       authIndex,
		Source:          maskSource(rawSource),
		SourceHash:      hashString(rawSource),
		APIKeyHash:      hashString(apiKey),
		InputTokens:     detail.InputTokens,
		OutputTokens:    detail.OutputTokens,
		ReasoningTokens: detail.ReasoningTokens,
		CachedTokens:    cachedTokens,
		CacheTokens:     cacheTokens,
		TotalTokens:     totalTokens,
		Failed:          record.Failed,
		CreatedAtMS:     time.Now().UnixMilli(),
	}
	if record.Latency > 0 {
		latency := record.Latency.Milliseconds()
		event.LatencyMS = &latency
	}
	if snapshot != nil && authIndex != "" {
		if snap, ok := snapshot(authIndex); ok {
			event.AccountSnapshot = snap.Account
			event.AuthLabelSnapshot = snap.Label
			event.AuthFileSnapshot = snap.FileName
			event.AuthProviderSnapshot = snap.Provider
			event.AuthProjectIDSnapshot = snap.ProjectID
			event.AuthSnapshotAtMS = snap.CapturedAtMS
		}
	}
	if event.AuthProviderSnapshot == "" {
		event.AuthProviderSnapshot = provider
	}
	event.EventHash = buildEventHash(event)
	return event
}
