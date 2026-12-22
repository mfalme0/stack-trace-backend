package platform

import (
	"os"
	"strconv"
	"time"
)

type Config struct {
	App          AppConfig
	Database     DatabaseConfig
	Redis        RedisConfig
	Auth         AuthConfig
	Server       ServerConfig
	Telemetry    TelemetryConfig
	Storage      StorageConfig
	Verification VerificationConfig
	Payment      PaymentConfig
}

type AppConfig struct {
	Environment string
	LogLevel    string
}

type DatabaseConfig struct {
	DSN             string
	MaxConns        int32
	MinConns        int32
	MaxConnLifetime time.Duration
	MaxConnIdleTime time.Duration
}

type RedisConfig struct {
	Address  string
	Password string
	DB       int
	PoolSize int
}

type AuthConfig struct {
	AccessTokenSecret  string
	RefreshTokenSecret string
	AccessTokenTTL     time.Duration
	RefreshTokenTTL    time.Duration
	Issuer             string
	Audience           string
}

type ServerConfig struct {
	Address         string
	ReadTimeout     time.Duration
	WriteTimeout    time.Duration
	IdleTimeout     time.Duration
	ShutdownTimeout time.Duration
}

type TelemetryConfig struct {
	OTLPEndpoint    string
	ServiceName     string
	MetricsEnabled  bool
	TracingEnabled  bool
	SampleRate      float64
}

type StorageConfig struct {
	Endpoint        string
	AccessKey       string
	SecretKey       string
	Bucket          string
	Region          string
	UseSSL          bool
	QuarantinePrefix string
}

type VerificationConfig struct {
	Provider           string
	SmileIDAPIKey      string
	SmileIDAPISecret   string
	SmileIDWebhookSecret string
	SmileIDBaseURL     string
	WebhookBaseURL     string
}

type PaymentConfig struct {
	AppleBundleID      string
	AppleKeyID         string
	AppleTeamID        string
	ApplePrivateKey    string
	GooglePlayPackageName string
	GooglePlayServiceAccountJSON string
	MpesaConsumerKey   string
	MpesaConsumerSecret string
	MpesaShortCode     string
	MpesaPasskey       string
	MpesaCallbackURL   string
	StripeSecretKey    string
	StripeWebhookSecret string
	StripePublishableKey string
}

func Load() *Config {
	return &Config{
		App: AppConfig{
			Environment: getEnv("APP_ENV", "development"),
			LogLevel:    getEnv("LOG_LEVEL", "info"),
		},
		Database: DatabaseConfig{
			DSN:             getEnv("DATABASE_DSN", "postgres://postgres:postgres@localhost:5432/stacktrace?sslmode=disable"),
			MaxConns:        getEnvInt32("DATABASE_MAX_CONNS", 20),
			MinConns:        getEnvInt32("DATABASE_MIN_CONNS", 5),
			MaxConnLifetime: getEnvDuration("DATABASE_MAX_CONN_LIFETIME", "1h"),
			MaxConnIdleTime: getEnvDuration("DATABASE_MAX_CONN_IDLE_TIME", "30m"),
		},
		Redis: RedisConfig{
			Address:  getEnv("REDIS_ADDRESS", "localhost:6379"),
			Password: getEnv("REDIS_PASSWORD", ""),
			DB:       getEnvInt("REDIS_DB", 0),
			PoolSize: getEnvInt("REDIS_POOL_SIZE", 10),
		},
		Auth: AuthConfig{
			AccessTokenSecret:  getEnv("ACCESS_TOKEN_SECRET", "dev-access-secret-change-in-production"),
			RefreshTokenSecret: getEnv("REFRESH_TOKEN_SECRET", "dev-refresh-secret-change-in-production"),
			AccessTokenTTL:     getEnvDuration("ACCESS_TOKEN_TTL", "15m"),
			RefreshTokenTTL:    getEnvDuration("REFRESH_TOKEN_TTL", "30d"),
			Issuer:             getEnv("TOKEN_ISSUER", "stacktrace"),
			Audience:           getEnv("TOKEN_AUDIENCE", "stacktrace-api"),
		},
		Server: ServerConfig{
			Address:         getEnv("SERVER_ADDRESS", ":8080"),
			ReadTimeout:     getEnvDuration("SERVER_READ_TIMEOUT", "10s"),
			WriteTimeout:    getEnvDuration("SERVER_WRITE_TIMEOUT", "30s"),
			IdleTimeout:     getEnvDuration("SERVER_IDLE_TIMEOUT", "60s"),
			ShutdownTimeout: getEnvDuration("SERVER_SHUTDOWN_TIMEOUT", "30s"),
		},
		Telemetry: TelemetryConfig{
			OTLPEndpoint:   getEnv("OTEL_ENDPOINT", ""),
			ServiceName:    getEnv("OTEL_SERVICE_NAME", "stacktrace-api"),
			MetricsEnabled: getEnvBool("OTEL_METRICS_ENABLED", true),
			TracingEnabled: getEnvBool("OTEL_TRACING_ENABLED", true),
			SampleRate:     getEnvFloat64("OTEL_SAMPLE_RATE", 0.1),
		},
		Storage: StorageConfig{
			Endpoint:         getEnv("S3_ENDPOINT", "http://localhost:9000"),
			AccessKey:        getEnv("S3_ACCESS_KEY", "minioadmin"),
			SecretKey:        getEnv("S3_SECRET_KEY", "minioadmin"),
			Bucket:           getEnv("S3_BUCKET", "stacktrace-media"),
			Region:           getEnv("S3_REGION", "us-east-1"),
			UseSSL:           getEnvBool("S3_USE_SSL", false),
			QuarantinePrefix: getEnv("S3_QUARANTINE_PREFIX", "quarantine/"),
		},
		Verification: VerificationConfig{
			Provider:             getEnv("VERIFICATION_PROVIDER", "mock"),
			SmileIDAPIKey:        getEnv("SMILE_ID_API_KEY", ""),
			SmileIDAPISecret:     getEnv("SMILE_ID_API_SECRET", ""),
			SmileIDWebhookSecret: getEnv("SMILE_ID_WEBHOOK_SECRET", ""),
			SmileIDBaseURL:       getEnv("SMILE_ID_BASE_URL", "https://api.smileidentity.com"),
			WebhookBaseURL:       getEnv("WEBHOOK_BASE_URL", "http://localhost:8080"),
		},
		Payment: PaymentConfig{
			AppleBundleID:            getEnv("APPLE_BUNDLE_ID", ""),
			AppleKeyID:               getEnv("APPLE_KEY_ID", ""),
			AppleTeamID:              getEnv("APPLE_TEAM_ID", ""),
			ApplePrivateKey:          getEnv("APPLE_PRIVATE_KEY", ""),
			GooglePlayPackageName:    getEnv("GOOGLE_PLAY_PACKAGE_NAME", ""),
			GooglePlayServiceAccountJSON: getEnv("GOOGLE_PLAY_SERVICE_ACCOUNT_JSON", ""),
			MpesaConsumerKey:         getEnv("MPESA_CONSUMER_KEY", ""),
			MpesaConsumerSecret:      getEnv("MPESA_CONSUMER_SECRET", ""),
			MpesaShortCode:           getEnv("MPESA_SHORT_CODE", ""),
			MpesaPasskey:             getEnv("MPESA_PASSKEY", ""),
			MpesaCallbackURL:         getEnv("MPESA_CALLBACK_URL", ""),
			StripeSecretKey:          getEnv("STRIPE_SECRET_KEY", ""),
			StripeWebhookSecret:      getEnv("STRIPE_WEBHOOK_SECRET", ""),
			StripePublishableKey:     getEnv("STRIPE_PUBLISHABLE_KEY", ""),
		},
	}
}

func getEnv(key, defaultValue string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return defaultValue
}

func getEnvInt(key string, defaultValue int) int {
	if value := os.Getenv(key); value != "" {
		if intVal, err := strconv.Atoi(value); err == nil {
			return intVal
		}
	}
	return defaultValue
}

func getEnvInt32(key string, defaultValue int32) int32 {
	if value := os.Getenv(key); value != "" {
		if intVal, err := strconv.ParseInt(value, 10, 32); err == nil {
			return int32(intVal)
		}
	}
	return defaultValue
}

func getEnvBool(key string, defaultValue bool) bool {
	if value := os.Getenv(key); value != "" {
		if boolVal, err := strconv.ParseBool(value); err == nil {
			return boolVal
		}
	}
	return defaultValue
}

func getEnvFloat64(key string, defaultValue float64) float64 {
	if value := os.Getenv(key); value != "" {
		if floatVal, err := strconv.ParseFloat(value, 64); err == nil {
			return floatVal
		}
	}
	return defaultValue
}

func getEnvDuration(key string, defaultValue string) time.Duration {
	if value := os.Getenv(key); value != "" {
		if duration, err := time.ParseDuration(value); err == nil {
			return duration
		}
	}
	duration, _ := time.ParseDuration(defaultValue)
	return duration
}