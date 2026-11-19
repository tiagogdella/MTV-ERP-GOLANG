package relay

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"mtv-erp/purchasing-service/internal/db"
)

type fakeStore struct {
	mu        sync.Mutex
	events    []db.OutboxEvent
	published map[string]bool
	fetchErr  error
	markErr   error
}

func newFakeStore(ids ...string) *fakeStore {
	s := &fakeStore{published: map[string]bool{}}
	for _, id := range ids {
		s.events = append(s.events, db.OutboxEvent{ID: id, EventType: "purchase.created", Payload: []byte(id)})
	}
	return s
}

func (s *fakeStore) FetchUnpublished(limit int) ([]db.OutboxEvent, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.fetchErr != nil {
		return nil, s.fetchErr
	}
	var pending []db.OutboxEvent
	for _, e := range s.events {
		if !s.published[e.ID] && len(pending) < limit {
			pending = append(pending, e)
		}
	}
	return pending, nil
}

func (s *fakeStore) MarkPublished(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.markErr != nil {
		return s.markErr
	}
	s.published[id] = true
	return nil
}

func (s *fakeStore) isPublished(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.published[id]
}

type fakePublisher struct {
	mu     sync.Mutex
	sent   []string
	failOn map[string]error
}

func (p *fakePublisher) Publish(ctx context.Context, eventID, eventType string, payload []byte) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if _, ok := ctx.Deadline(); !ok {
		return errors.New("publish sem timeout")
	}
	if err := p.failOn[eventID]; err != nil {
		return err
	}
	p.sent = append(p.sent, eventID)
	return nil
}

func (p *fakePublisher) sentIDs() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.sent...)
}

var testConfig = Config{Interval: 20 * time.Millisecond, BatchSize: 2, PublishTimeout: time.Second}

func TestPublishPending_PublishesInOrderAndMarks(t *testing.T) {
	store := newFakeStore("e1", "e2", "e3")
	publisher := &fakePublisher{}
	r := New(store, publisher, testConfig)

	n, err := r.PublishPending(context.Background())

	require.NoError(t, err)
	assert.Equal(t, 2, n, "respeita o tamanho do lote")
	assert.Equal(t, []string{"e1", "e2"}, publisher.sentIDs())
	assert.True(t, store.isPublished("e1"))
	assert.True(t, store.isPublished("e2"))
	assert.False(t, store.isPublished("e3"))
}

func TestPublishPending_StopsOnPublishErrorWithoutMarking(t *testing.T) {
	store := newFakeStore("e1", "e2")
	publisher := &fakePublisher{failOn: map[string]error{"e1": errors.New("broker fora do ar")}}
	r := New(store, publisher, testConfig)

	n, err := r.PublishPending(context.Background())

	require.Error(t, err)
	assert.Equal(t, 0, n)
	assert.Empty(t, publisher.sentIDs(), "não pula o evento que falhou para não publicar fora de ordem")
	assert.False(t, store.isPublished("e1"))
	assert.False(t, store.isPublished("e2"))
}

func TestPublishPending_MarkErrorKeepsEventPending(t *testing.T) {
	store := newFakeStore("e1")
	store.markErr = errors.New("banco fora do ar")
	publisher := &fakePublisher{}
	r := New(store, publisher, testConfig)

	_, err := r.PublishPending(context.Background())

	require.Error(t, err)
	assert.Equal(t, []string{"e1"}, publisher.sentIDs())
	assert.False(t, store.isPublished("e1"), "será republicado na próxima rodada (at-least-once)")
}

func TestPublishPending_FetchError(t *testing.T) {
	store := newFakeStore()
	store.fetchErr = errors.New("banco fora do ar")
	r := New(store, &fakePublisher{}, testConfig)

	_, err := r.PublishPending(context.Background())

	require.Error(t, err)
}

func TestPublishPending_CanceledContextPublishesNothing(t *testing.T) {
	store := newFakeStore("e1")
	publisher := &fakePublisher{}
	r := New(store, publisher, testConfig)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, err := r.PublishPending(ctx)

	require.ErrorIs(t, err, context.Canceled)
	assert.Empty(t, publisher.sentIDs())
}

func TestRun_DrainsFullBatchesAndRecoversAfterFailure(t *testing.T) {
	store := newFakeStore("e1", "e2", "e3", "e4", "e5")
	publisher := &fakePublisher{failOn: map[string]error{"e4": errors.New("broker fora do ar")}}
	r := New(store, publisher, testConfig)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { r.Run(ctx); close(done) }()

	require.Eventually(t, func() bool { return store.isPublished("e3") }, time.Second, 5*time.Millisecond)
	assert.False(t, store.isPublished("e4"))

	publisher.mu.Lock()
	publisher.failOn = nil
	publisher.mu.Unlock()

	require.Eventually(t, func() bool { return store.isPublished("e5") }, time.Second, 5*time.Millisecond)
	assert.Equal(t, []string{"e1", "e2", "e3", "e4", "e5"}, publisher.sentIDs())

	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("Run não parou depois do cancelamento")
	}
}
