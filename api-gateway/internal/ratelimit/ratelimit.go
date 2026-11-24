// Package ratelimit limita requisições em endpoints sensíveis a abuso (item 7.4).
package ratelimit

import (
	"log/slog"
	"net"
	"net/http"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5/middleware"
	"github.com/go-chi/httprate"

	"mtv-erp/api-gateway/internal/json"
)

// PerIP limita cada IP a `limit` requisições por `window` (janela deslizante do
// httprate). Estourou → 429 com Retry-After. Usado no login contra força bruta.
//
// A chave é o IP da conexão (RemoteAddr), de propósito: headers como
// X-Forwarded-For podem ser forjados pelo cliente para fugir do limite. Atrás de
// um proxy (Ingress), todos chegariam com o IP do proxy — aí o certo é o proxy
// limitar ou repassar um IP confiável.
func PerIP(limit int, window time.Duration) func(http.Handler) http.Handler {
	return httprate.LimitBy(limit, window, clientIP,
		httprate.WithLimitHandler(func(w http.ResponseWriter, r *http.Request) {
			slog.Warn("rate limit excedido",
				"request_id", middleware.GetReqID(r.Context()),
				"route", r.URL.Path,
				"remote_ip", r.RemoteAddr,
			)
			w.Header().Set("Retry-After", strconv.Itoa(int(window.Seconds())))
			json.WriteError(w, http.StatusTooManyRequests, "muitas tentativas; aguarde um pouco e tente de novo")
		}),
	)
}

func clientIP(r *http.Request) (string, error) {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	return httprate.CanonicalizeIP(host), nil
}
