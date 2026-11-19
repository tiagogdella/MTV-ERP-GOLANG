package relay

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"mtv-erp/purchasing-service/internal/db"
)

// countingStore conta quantas vezes o relay buscou a outbox.
type countingStore struct {
	*fakeStore
	fetches atomic.Int64
}

func (s *countingStore) FetchUnpublished(limit int) ([]db.OutboxEvent, error) {
	s.fetches.Add(1)
	return s.fakeStore.FetchUnpublished(limit)
}

// blockingPublisher só retorna quando o ctx do Publish acaba (broker pendurado).
type blockingPublisher struct{ calls atomic.Int64 }

func (p *blockingPublisher) Publish(ctx context.Context, _, _ string, _ []byte) error {
	p.calls.Add(1)
	<-ctx.Done()
	return ctx.Err()
}

func runInBackground(t *testing.T, r *Relay) (context.CancelFunc, chan struct{}) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { r.Run(ctx); close(done) }()
	return cancel, done
}

func waitStopped(t *testing.T, done chan struct{}, within time.Duration) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(within):
		t.Fatalf("Run não parou em %s depois do cancelamento", within)
	}
}

func TestPublishPending_EmptyOutbox(t *testing.T) {
	store := newFakeStore()
	publisher := &fakePublisher{}
	r := New(store, publisher, testConfig)

	n, err := r.PublishPending(context.Background())

	require.NoError(t, err)
	assert.Equal(t, 0, n)
	assert.Empty(t, publisher.sentIDs())
}

func TestPublishPending_FailureMidBatchKeepsPrefixMarked(t *testing.T) {
	store := newFakeStore("e1", "e2", "e3")
	publisher := &fakePublisher{failOn: map[string]error{"e2": errors.New("evento não roteado")}}
	r := New(store, publisher, Config{Interval: time.Second, BatchSize: 10, PublishTimeout: time.Second})

	n, err := r.PublishPending(context.Background())

	require.Error(t, err)
	assert.Equal(t, 1, n, "conta só o que foi publicado e marcado")
	assert.True(t, store.isPublished("e1"))
	assert.False(t, store.isPublished("e2"))
	assert.False(t, store.isPublished("e3"), "não publica e3 por cima de e2 (ordem)")
	assert.Equal(t, []string{"e1"}, publisher.sentIDs())
}

func TestPublishPending_PublishTimeoutIsApplied(t *testing.T) {
	store := newFakeStore("e1")
	publisher := &blockingPublisher{}
	r := New(store, publisher, Config{Interval: time.Second, BatchSize: 10, PublishTimeout: 30 * time.Millisecond})

	start := time.Now()
	_, err := r.PublishPending(context.Background())

	require.ErrorIs(t, err, context.DeadlineExceeded)
	assert.Less(t, time.Since(start), time.Second, "broker pendurado não trava a rodada além do PublishTimeout")
	assert.False(t, store.isPublished("e1"))
}

func TestRun_MarkErrorRepublishesNextRound(t *testing.T) {
	store := newFakeStore("e1")
	store.markErr = errors.New("banco fora do ar")
	publisher := &fakePublisher{}
	r := New(store, publisher, testConfig)
	cancel, done := runInBackground(t, r)

	require.Eventually(t, func() bool { return len(publisher.sentIDs()) >= 2 }, time.Second, 5*time.Millisecond,
		"evento publicado e não marcado deve ser republicado (at-least-once)")

	store.mu.Lock()
	store.markErr = nil
	store.mu.Unlock()
	require.Eventually(t, func() bool { return store.isPublished("e1") }, time.Second, 5*time.Millisecond)

	cancel()
	waitStopped(t, done, time.Second)
}

func TestRun_StopsPromptlyWhilePublishIsBlocked(t *testing.T) {
	store := newFakeStore("e1")
	publisher := &blockingPublisher{}
	r := New(store, publisher, Config{Interval: time.Hour, BatchSize: 10, PublishTimeout: time.Hour})
	cancel, done := runInBackground(t, r)

	require.Eventually(t, func() bool { return publisher.calls.Load() == 1 }, time.Second, 5*time.Millisecond)
	cancel()

	waitStopped(t, done, time.Second)
	assert.False(t, store.isPublished("e1"))
}

func TestRun_PartialBatchWaitsForTicker(t *testing.T) {
	store := &countingStore{fakeStore: newFakeStore("e1")}
	r := New(store, &fakePublisher{}, Config{Interval: time.Hour, BatchSize: 10, PublishTimeout: time.Second})
	cancel, done := runInBackground(t, r)

	require.Eventually(t, func() bool { return store.isPublished("e1") }, time.Second, 5*time.Millisecond)
	time.Sleep(50 * time.Millisecond)
	assert.Equal(t, int64(1), store.fetches.Load(), "lote incompleto não deve buscar de novo antes do intervalo")

	cancel()
	waitStopped(t, done, time.Second)
}

// Lote exatamente cheio: publica tudo, busca de novo, vem vazio e espera.
func TestRun_ExactFullBatchThenWaits(t *testing.T) {
	store := &countingStore{fakeStore: newFakeStore("e1", "e2")}
	r := New(store, &fakePublisher{}, Config{Interval: time.Hour, BatchSize: 2, PublishTimeout: time.Second})
	cancel, done := runInBackground(t, r)

	require.Eventually(t, func() bool { return store.isPublished("e2") }, time.Second, 5*time.Millisecond)
	time.Sleep(50 * time.Millisecond)
	assert.Equal(t, int64(2), store.fetches.Load())

	cancel()
	waitStopped(t, done, time.Second)
}

// BatchSize <= 0: o repositório devolve lista vazia e published(0) < BatchSize(0)
// é falso, então o laço interno nunca sai — busy loop martelando o banco.
func TestRun_ZeroBatchSizeDoesNotBusyLoop(t *testing.T) {
	store := &countingStore{fakeStore: newFakeStore("e1")}
	r := New(store, &fakePublisher{}, Config{Interval: time.Hour, BatchSize: 0, PublishTimeout: time.Second})
	cancel, done := runInBackground(t, r)
	defer func() { cancel(); <-done }()

	time.Sleep(50 * time.Millisecond)
	assert.LessOrEqual(t, store.fetches.Load(), int64(2), "com BatchSize 0 o relay não pode buscar sem parar")
}

// Interval 0 faz time.NewTicker entrar em pânico e derrubar o processo.
func TestRun_ZeroIntervalDoesNotPanic(t *testing.T) {
	r := New(newFakeStore(), &fakePublisher{}, Config{Interval: 0, BatchSize: 10, PublishTimeout: time.Second})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	assert.NotPanics(t, func() { r.Run(ctx) })
}
