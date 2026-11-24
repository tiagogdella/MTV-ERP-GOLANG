package viacep

import (
	"context"
	"errors"
	"log/slog"
	"math/rand/v2"
	"strings"
	"sync"
	"time"

	"github.com/sony/gobreaker/v2"
)

// ErrCircuitOpen: o ViaCEP falhou seguidas vezes e o circuito está aberto — nem
// tentamos chamar, e não há endereço em cache para esse CEP. Tipo: Infra.
var ErrCircuitOpen = errors.New("consulta de CEP temporariamente desativada")

type ResilienceConfig struct {
	MaxAttempts    int           // tentativas por consulta (1 = sem retry)
	BaseBackoff    time.Duration // pausa antes da 2ª tentativa; dobra a cada uma (+ jitter)
	FailuresToOpen uint32        // consultas seguidas com falha de infra que abrem o circuito
	OpenTimeout    time.Duration // quanto tempo fica aberto antes de testar de novo (meio-aberto)
	CacheTTL       time.Duration // validade do endereço guardado para o fallback
}

func DefaultResilienceConfig() ResilienceConfig {
	return ResilienceConfig{
		MaxAttempts:    3,
		BaseBackoff:    200 * time.Millisecond,
		FailuresToOpen: 3,
		OpenTimeout:    30 * time.Second,
		CacheTTL:       24 * time.Hour,
	}
}

const maxCachedCEPs = 1000

type cachedAddress struct {
	addr     Address
	storedAt time.Time
}

// ResilientClient protege as chamadas ao ViaCEP (itens 7.2 e 7.3):
//   - retry com backoff exponencial + jitter, só em erro transitório (timeout,
//     conexão recusada, 5xx) — nunca em CEP inválido (400) ou inexistente;
//   - circuit breaker (fechado → aberto → meio-aberto) por cima do retry;
//   - fallback: com o circuito aberto (ou o ViaCEP falhando), devolve o endereço
//     já consultado antes, se estiver em cache; senão ErrCircuitOpen (→ 503).
type ResilientClient struct {
	client  *Client
	cfg     ResilienceConfig
	breaker *gobreaker.CircuitBreaker[*Address]

	mu    sync.RWMutex
	cache map[string]cachedAddress
}

func NewResilientClient(client *Client, cfg ResilienceConfig) *ResilientClient {
	if cfg.MaxAttempts < 1 {
		cfg.MaxAttempts = 1
	}
	r := &ResilientClient{client: client, cfg: cfg, cache: map[string]cachedAddress{}}
	r.breaker = gobreaker.NewCircuitBreaker[*Address](gobreaker.Settings{
		Name:        "viacep",
		MaxRequests: 1, // meio-aberto: deixa passar 1 consulta de teste
		Timeout:     cfg.OpenTimeout,
		ReadyToTrip: func(c gobreaker.Counts) bool {
			return c.ConsecutiveFailures >= cfg.FailuresToOpen
		},
		// Erro de negócio não é falha do ViaCEP: não conta para abrir o circuito.
		IsSuccessful: func(err error) bool {
			return err == nil || errors.Is(err, ErrInvalidCEP) || errors.Is(err, ErrNotFound)
		},
		OnStateChange: func(name string, from, to gobreaker.State) {
			slog.Warn("circuit breaker mudou de estado", "breaker", name, "from", from.String(), "to", to.String())
		},
	})
	return r
}

// State expõe o estado do circuito (closed, open, half-open) — útil em teste e demo.
func (r *ResilientClient) State() string { return r.breaker.State().String() }

func (r *ResilientClient) Lookup(ctx context.Context, cep string) (*Address, error) {
	cep = strings.ReplaceAll(cep, "-", "")
	addr, err := r.breaker.Execute(func() (*Address, error) {
		return r.lookupWithRetry(ctx, cep)
	})
	if err == nil {
		r.store(cep, addr)
		return addr, nil
	}

	circuitOpen := errors.Is(err, gobreaker.ErrOpenState) || errors.Is(err, gobreaker.ErrTooManyRequests)
	if circuitOpen || errors.Is(err, ErrTimeout) || errors.Is(err, ErrUnavailable) {
		if cached, ok := r.cached(cep); ok {
			slog.Warn("ViaCEP indisponível, usando endereço em cache (fallback)", "cep", cep, "circuit", r.State())
			return cached, nil
		}
	}
	if circuitOpen {
		return nil, ErrCircuitOpen
	}
	return nil, err
}

func (r *ResilientClient) lookupWithRetry(ctx context.Context, cep string) (*Address, error) {
	var lastErr error
	for attempt := 1; attempt <= r.cfg.MaxAttempts; attempt++ {
		addr, err := r.client.Lookup(ctx, cep)
		if err == nil || !retryable(err) {
			return addr, err
		}
		lastErr = err
		if attempt == r.cfg.MaxAttempts {
			break
		}

		// Backoff exponencial com jitter: 200ms, 400ms... ± até 50%. O jitter evita
		// que vários clientes tentem de novo exatamente no mesmo instante.
		backoff := r.cfg.BaseBackoff << (attempt - 1)
		backoff += time.Duration(rand.Int64N(int64(backoff)/2 + 1))
		slog.Warn("ViaCEP falhou, tentando de novo", "cep", cep, "attempt", attempt, "retry_in_ms", backoff.Milliseconds(), "error", err)

		select {
		case <-ctx.Done():
			return nil, lastErr
		case <-time.After(backoff):
		}
	}
	return nil, lastErr
}

// retryable: só vale tentar de novo o que pode ser passageiro.
func retryable(err error) bool {
	return errors.Is(err, ErrTimeout) || errors.Is(err, ErrUnavailable)
}

func (r *ResilientClient) store(cep string, addr *Address) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.cache[cep]; !exists && len(r.cache) >= maxCachedCEPs {
		return
	}
	r.cache[cep] = cachedAddress{addr: *addr, storedAt: time.Now()}
}

func (r *ResilientClient) cached(cep string) (*Address, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	entry, ok := r.cache[cep]
	if !ok || time.Since(entry.storedAt) > r.cfg.CacheTTL {
		return nil, false
	}
	addr := entry.addr
	return &addr, true
}
