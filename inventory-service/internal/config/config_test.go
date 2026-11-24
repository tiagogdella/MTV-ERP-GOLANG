package config

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func validConfig() Config {
	return Config{
		Port:                  "8080",
		Environment:           "local",
		DatabaseURL:           "postgres://usuario@localhost:5432/inventory",
		GRPCPort:              "9090",
		RabbitMQURL:           "amqp://usuario@localhost:5672/",
		ServiceTokenPublicKey: "chave-publica-base64",
	}
}

func TestValidate_Valid(t *testing.T) {
	require.NoError(t, validConfig().validate())
}

func TestValidate_RabbitMQURL(t *testing.T) {
	cases := []struct {
		name string
		url  string
	}{
		{"vazia", ""},
		{"só espaços", "   "},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := validConfig()
			cfg.RabbitMQURL = tc.url
			err := cfg.validate()
			require.Error(t, err)
			assert.Contains(t, err.Error(), "RABBITMQ_URL")
		})
	}
}
