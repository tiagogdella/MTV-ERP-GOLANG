package ratelimit

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func request(handler http.Handler, remoteAddr string, forwardedFor string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", nil)
	r.RemoteAddr = remoteAddr
	if forwardedFor != "" {
		r.Header.Set("X-Forwarded-For", forwardedFor)
	}
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	return w
}

func TestPerIP_BlocksAfterLimit(t *testing.T) {
	ok := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) })
	handler := PerIP(3, time.Minute)(ok)

	for i := range 3 {
		assert.Equal(t, http.StatusOK, request(handler, "10.0.0.1:5000", "").Code, "tentativa %d", i+1)
	}
	blocked := request(handler, "10.0.0.1:5001", "")

	assert.Equal(t, http.StatusTooManyRequests, blocked.Code, "4ª tentativa do mesmo IP (porta diferente não engana)")
	assert.Equal(t, "60", blocked.Header().Get("Retry-After"))
	assert.Contains(t, blocked.Body.String(), "muitas tentativas")
}

func TestPerIP_OtherIPsAreNotAffected(t *testing.T) {
	ok := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) })
	handler := PerIP(1, time.Minute)(ok)

	request(handler, "10.0.0.1:5000", "")

	assert.Equal(t, http.StatusTooManyRequests, request(handler, "10.0.0.1:5000", "").Code)
	assert.Equal(t, http.StatusOK, request(handler, "10.0.0.2:5000", "").Code, "um usuário bloqueado não bloqueia os outros")
}

func TestPerIP_ForgedForwardedForDoesNotBypass(t *testing.T) {
	ok := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) })
	handler := PerIP(1, time.Minute)(ok)

	request(handler, "10.0.0.1:5000", "1.1.1.1")

	assert.Equal(t, http.StatusTooManyRequests, request(handler, "10.0.0.1:5000", "2.2.2.2").Code,
		"trocar o X-Forwarded-For não zera o limite")
}
