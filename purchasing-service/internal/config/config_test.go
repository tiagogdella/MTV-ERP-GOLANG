package config

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func validEnv() map[string]string {
	return map[string]string{
		"PORT":                     "8080",
		"DATABASE_URL":             "postgres://u:p@localhost:5432/purchasing?sslmode=disable",
		"CATALOG_SERVICE_ADDR":     "localhost:9091",
		"RABBITMQ_URL":             "amqp://guest:guest@localhost:5672/",
		"SERVICE_TOKEN_PUBLIC_KEY": "chave-publica-base64",
		"AUTH_SERVICE_ADDR":        "localhost:9090",
		"SERVICE_CLIENT_SECRET":    "segredo-do-purchasing",
	}
}

func setEnv(t *testing.T, env map[string]string) {
	t.Helper()
	for _, k := range []string{"PORT", "ENVIRONMENT", "DATABASE_URL", "GRPC_PORT", "CATALOG_SERVICE_ADDR", "RABBITMQ_URL", "SERVICE_TOKEN_PUBLIC_KEY", "AUTH_SERVICE_ADDR", "SERVICE_CLIENT_ID", "SERVICE_CLIENT_SECRET"} {
		t.Setenv(k, env[k])
	}
}

func TestLoad_Valid(t *testing.T) {
	setEnv(t, validEnv())

	cfg, err := Load()

	require.NoError(t, err)
	assert.Equal(t, "amqp://guest:guest@localhost:5672/", cfg.RabbitMQURL)
	assert.Equal(t, "9090", cfg.GRPCPort, "default do GRPC_PORT")
	assert.Equal(t, "purchasing-service", cfg.ServiceClientID, "default do SERVICE_CLIENT_ID")
}

func TestLoad_MissingRequired(t *testing.T) {
	tests := []struct {
		name string
		key  string
		want string
	}{
		{"sem DATABASE_URL", "DATABASE_URL", "DATABASE_URL"},
		{"sem CATALOG_SERVICE_ADDR", "CATALOG_SERVICE_ADDR", "CATALOG_SERVICE_ADDR"},
		{"sem RABBITMQ_URL", "RABBITMQ_URL", "RABBITMQ_URL"},
		{"sem SERVICE_TOKEN_PUBLIC_KEY", "SERVICE_TOKEN_PUBLIC_KEY", "SERVICE_TOKEN_PUBLIC_KEY"},
		{"sem AUTH_SERVICE_ADDR", "AUTH_SERVICE_ADDR", "AUTH_SERVICE_ADDR"},
		{"sem SERVICE_CLIENT_SECRET", "SERVICE_CLIENT_SECRET", "SERVICE_CLIENT_SECRET"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := validEnv()
			delete(env, tt.key)
			setEnv(t, env)

			_, err := Load()

			require.Error(t, err)
			assert.Contains(t, err.Error(), tt.want)
		})
	}
}

// RABBITMQ_URL só com espaços passa na validação e só falha no dial.
func TestLoad_BlankRabbitMQURL(t *testing.T) {
	env := validEnv()
	env["RABBITMQ_URL"] = "   "
	setEnv(t, env)

	_, err := Load()

	assert.Error(t, err, "RABBITMQ_URL em branco deveria ser rejeitada na subida")
}
