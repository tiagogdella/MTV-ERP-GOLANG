package config

import (
	"fmt"
	"os"
)

type Config struct {
	Port        string
	Environment string
	DatabaseURL string
	JWTSecret   string
	GRPCPort    string
	// Item 9.1: chave privada Ed25519 (seed em base64) que assina os tokens de
	// serviço, e os segredos de cada serviço cliente ("id=segredo,id2=segredo").
	ServiceTokenPrivateKey string
	ServiceClients         string
}

func Load() (Config, error) {
	cfg := Config{
		Port:                   getEnv("PORT", "8080"),
		Environment:            getEnv("ENVIRONMENT", "local"),
		DatabaseURL:            getEnv("DATABASE_URL", ""),
		JWTSecret:              getEnv("JWT_SECRET", ""),
		GRPCPort:               getEnv("GRPC_PORT", "9090"),
		ServiceTokenPrivateKey: getEnv("SERVICE_TOKEN_PRIVATE_KEY", ""),
		ServiceClients:         getEnv("SERVICE_CLIENTS", ""),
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

	if c.JWTSecret == "" {
		return fmt.Errorf("JWT_SECRET não pode ser vazio")
	}

	if c.ServiceTokenPrivateKey == "" {
		return fmt.Errorf("SERVICE_TOKEN_PRIVATE_KEY não pode ser vazio")
	}

	if c.ServiceClients == "" {
		return fmt.Errorf("SERVICE_CLIENTS não pode ser vazio")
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
