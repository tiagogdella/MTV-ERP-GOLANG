package config

import (
	"fmt"
	"os"
	"strings"
)

type Config struct {
	Port                  string
	Environment           string
	DatabaseURL           string
	GRPCPort              string
	ServiceTokenPublicKey string // item 9.1: chave pública Ed25519 (base64) que verifica tokens de serviço
	// Item 9.1: identidade do purchasing ao chamar o catalog (token pedido ao auth).
	AuthServiceAddr     string
	ServiceClientID     string
	ServiceClientSecret string
	CatalogServiceAddr  string
	RabbitMQURL         string
}

func Load() (Config, error) {
	cfg := Config{
		Port:                  getEnv("PORT", "8080"),
		Environment:           getEnv("ENVIRONMENT", "local"),
		DatabaseURL:           getEnv("DATABASE_URL", ""),
		GRPCPort:              getEnv("GRPC_PORT", "9090"),
		ServiceTokenPublicKey: getEnv("SERVICE_TOKEN_PUBLIC_KEY", ""),
		AuthServiceAddr:       getEnv("AUTH_SERVICE_ADDR", ""),
		ServiceClientID:       getEnv("SERVICE_CLIENT_ID", "purchasing-service"),
		ServiceClientSecret:   getEnv("SERVICE_CLIENT_SECRET", ""),
		CatalogServiceAddr:    getEnv("CATALOG_SERVICE_ADDR", ""),
		RabbitMQURL:           getEnv("RABBITMQ_URL", ""),
	}

	if err := cfg.validate(); err != nil {
		return Config{}, err
	}

	return cfg, nil
}

func (c Config) validate() error {
	if c.Port == "" {
		return fmt.Errorf("PORT não pode ser vazio")
	}

	if c.DatabaseURL == "" {
		return fmt.Errorf("DATABASE_URL não pode ser vazio")
	}

	if c.CatalogServiceAddr == "" {
		return fmt.Errorf("CATALOG_SERVICE_ADDR não pode ser vazio")
	}

	if strings.TrimSpace(c.RabbitMQURL) == "" {
		return fmt.Errorf("RABBITMQ_URL não pode ser vazio")
	}

	if c.ServiceTokenPublicKey == "" {
		return fmt.Errorf("SERVICE_TOKEN_PUBLIC_KEY não pode ser vazio")
	}

	if c.AuthServiceAddr == "" {
		return fmt.Errorf("AUTH_SERVICE_ADDR não pode ser vazio")
	}

	if c.ServiceClientSecret == "" {
		return fmt.Errorf("SERVICE_CLIENT_SECRET não pode ser vazio")
	}

	return nil
}

func getEnv(key, fallback string) string {
	value := os.Getenv(key)
	if value == "" {
		return fallback
	}
	return value
}
