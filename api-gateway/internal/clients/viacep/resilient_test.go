package viacep

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const okBody = `{"cep":"88010-000","logradouro":"Rua Felipe Schmidt","bairro":"Centro","localidade":"Florianópolis","uf":"SC"}`

// fakeViaCEP responde conforme `status` (trocável no meio do teste) e conta as chamadas.
type fakeViaCEP struct {
	hits   atomic.Int32
	status atomic.Int32
}

func newFakeViaCEP(t *testing.T, status int) (*fakeViaCEP, *httptest.Server) {
	f := &fakeViaCEP{}
	f.status.Store(int32(status))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.hits.Add(1)
		code := int(f.status.Load())
		w.WriteHeader(code)
		if code == http.StatusOK {
			w.Write([]byte(okBody))
		}
	}))
	t.Cleanup(srv.Close)
	return f, srv
}

func testConfig() ResilienceConfig {
	return ResilienceConfig{MaxAttempts: 3, BaseBackoff: time.Millisecond, FailuresToOpen: 2, OpenTimeout: 100 * time.Millisecond, CacheTTL: time.Hour}
}

func TestResilient_RetriesTransientErrorThenSucceeds(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if hits.Add(1) < 3 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.Write([]byte(okBody))
	}))
	defer srv.Close()
	c := NewResilientClient(NewClient(srv.URL, time.Second), testConfig())

	addr, err := c.Lookup(context.Background(), "88010-000")

	require.NoError(t, err)
	assert.Equal(t, "Florianópolis", addr.City)
	assert.Equal(t, int32(3), hits.Load(), "2 falhas de 503 + 1 sucesso")
}

func TestResilient_DoesNotRetryBusinessErrors(t *testing.T) {
	fake, srv := newFakeViaCEP(t, http.StatusBadRequest)
	c := NewResilientClient(NewClient(srv.URL, time.Second), testConfig())

	_, err := c.Lookup(context.Background(), "88010000")

	assert.ErrorIs(t, err, ErrInvalidCEP)
	assert.Equal(t, int32(1), fake.hits.Load(), "400 é erro de negócio: não tenta de novo")
}

func TestResilient_BusinessErrorsDoNotOpenCircuit(t *testing.T) {
	_, srv := newFakeViaCEP(t, http.StatusBadRequest)
	c := NewResilientClient(NewClient(srv.URL, time.Second), testConfig())

	for range 5 {
		c.Lookup(context.Background(), "88010000")
	}

	assert.Equal(t, "closed", c.State(), "CEP inválido não é culpa do ViaCEP")
}

func TestResilient_CircuitOpensAndStopsCallingViaCEP(t *testing.T) {
	fake, srv := newFakeViaCEP(t, http.StatusServiceUnavailable)
	c := NewResilientClient(NewClient(srv.URL, time.Second), testConfig())

	for range 2 { // FailuresToOpen = 2 consultas (cada uma com 3 tentativas)
		_, err := c.Lookup(context.Background(), "88010000")
		assert.ErrorIs(t, err, ErrUnavailable)
	}
	require.Equal(t, "open", c.State())
	hitsWhenOpened := fake.hits.Load()
	assert.Equal(t, int32(6), hitsWhenOpened)

	_, err := c.Lookup(context.Background(), "88010000")

	assert.ErrorIs(t, err, ErrCircuitOpen)
	assert.Equal(t, hitsWhenOpened, fake.hits.Load(), "com o circuito aberto nem chama o ViaCEP")
}

func TestResilient_HalfOpenClosesAfterSuccessfulProbe(t *testing.T) {
	fake, srv := newFakeViaCEP(t, http.StatusServiceUnavailable)
	c := NewResilientClient(NewClient(srv.URL, time.Second), testConfig())
	for range 2 {
		c.Lookup(context.Background(), "88010000")
	}
	require.Equal(t, "open", c.State())

	fake.status.Store(http.StatusOK) // ViaCEP voltou
	time.Sleep(150 * time.Millisecond)
	require.Equal(t, "half-open", c.State(), "depois do OpenTimeout, deixa uma consulta de teste passar")

	addr, err := c.Lookup(context.Background(), "88010000")

	require.NoError(t, err)
	assert.Equal(t, "Florianópolis", addr.City)
	assert.Equal(t, "closed", c.State())
}

func TestResilient_FallbackServesCachedAddressWhenOpen(t *testing.T) {
	fake, srv := newFakeViaCEP(t, http.StatusOK)
	c := NewResilientClient(NewClient(srv.URL, time.Second), testConfig())
	_, err := c.Lookup(context.Background(), "88010-000")
	require.NoError(t, err)

	fake.status.Store(http.StatusServiceUnavailable) // ViaCEP caiu
	for range 2 {
		c.Lookup(context.Background(), "99999999")
	}
	require.Equal(t, "open", c.State())

	addr, err := c.Lookup(context.Background(), "88010000")
	require.NoError(t, err, "CEP já consultado vem do cache mesmo com o circuito aberto")
	assert.Equal(t, "Rua Felipe Schmidt", addr.Street)

	_, err = c.Lookup(context.Background(), "99999999")
	assert.ErrorIs(t, err, ErrCircuitOpen, "CEP nunca consultado: sem fallback, erro claro")
}

func TestResilient_RetryStopsWhenContextIsCanceled(t *testing.T) {
	fake, srv := newFakeViaCEP(t, http.StatusServiceUnavailable)
	cfg := testConfig()
	cfg.BaseBackoff = time.Second
	c := NewResilientClient(NewClient(srv.URL, time.Second), cfg)
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()

	start := time.Now()
	_, err := c.Lookup(ctx, "88010000")

	require.Error(t, err)
	assert.Less(t, time.Since(start), 500*time.Millisecond, "não fica dormindo no backoff depois que o cliente desistiu")
	assert.Equal(t, int32(1), fake.hits.Load())
	assert.False(t, errors.Is(err, ErrInvalidCEP))
}
