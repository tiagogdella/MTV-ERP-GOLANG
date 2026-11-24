package auth

import (
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

func TestGenerateAndValidateToken(t *testing.T) {
	token, err := GenerateToken("user-123", "admin", "test-secret")
	if err != nil {
		t.Fatalf("Expected no error, returned: %v", err)
	}

	claims, err := ValidateToken(token, "test-secret")
	if err != nil {
		t.Fatalf("Expected invalid token, returned: %v", err)
	}

	if claims.Subject != "user-123" {
		t.Errorf("expected sub 'user-123', returned '%s'", claims.Subject)
	}
	if claims.Role != "admin" {
		t.Errorf("expected role 'admin', returned '%s'", claims.Role)
	}
}

func TestValidateToken_WrongSecret(t *testing.T) {
	token, _ := GenerateToken("user-123", "admin", "test-secret")

	_, err := ValidateToken(token, "different-secret")
	if err == nil {
		t.Fatal("expected error validanting with the wrong secret")
	}
}
// Item 9.3: o algoritmo é imposto por quem verifica, nunca lido do token.
func TestValidateToken_RejectsOtherAlgorithms(t *testing.T) {
	const secret = "segredo-de-teste"
	claims := Claims{
		Role: "admin",
		RegisteredClaims: jwt.RegisteredClaims{
			Subject:   "usuario-1",
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour)),
		},
	}

	none, err := jwt.NewWithClaims(jwt.SigningMethodNone, claims).SignedString(jwt.UnsafeAllowNoneSignatureType)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ValidateToken(none, secret); err == nil {
		t.Error(`token com "alg":"none" foi aceito`)
	}

	hs512, err := jwt.NewWithClaims(jwt.SigningMethodHS512, claims).SignedString([]byte(secret))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ValidateToken(hs512, secret); err == nil {
		t.Error("token HS512 foi aceito, mas só HS256 é permitido")
	}
}

func TestValidateToken_RequiresExpiration(t *testing.T) {
	const secret = "segredo-de-teste"
	noExp, err := jwt.NewWithClaims(jwt.SigningMethodHS256, Claims{Role: "admin"}).SignedString([]byte(secret))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ValidateToken(noExp, secret); err == nil {
		t.Error("token sem exp foi aceito")
	}
}
