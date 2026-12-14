package config

import (
	"fmt"
	"strconv"
	"strings"

	platformconfig "meerkat/platform/config"
	"meerkat/platform/observability"
)

// Config holds all application configuration
type Config struct {
	Env           string
	Observability observability.Config
	Database      platformconfig.Database
	Auth          AuthConfig
	Services      ServicesConfig
	Server        ServerConfig
	Gemini        GeminiConfig
	S3            S3Config
	Storage       StorageConfig
	GitHub        GitHubConfig
	Kafka         KafkaConfig
	Platforms     PlatformsConfig
	ExternalURLs  ExternalURLsConfig
}

// AuthConfig holds authentication-related configuration
type AuthConfig struct {
	JWTSecret          string
	GoogleClientID     string
	GoogleClientSecret string
	GoogleRedirectURI  string
	AdminEmails        []string
}

// ServicesConfig holds external service API keys and configuration
type ServicesConfig struct {
	StripeSecretKey     string
	StripeWebhookSecret string
	ResendAPIKey        string
	DefaultEmailSender  string
	WebAppURI           string
	ProductName         string // platform-shared identifier stamped on Stripe metadata for cross-product webhook filtering
}

// ServerConfig holds HTTP server configuration
type ServerConfig struct {
	Port int
}

// GeminiConfig holds Google Gemini API configuration
type GeminiConfig struct {
	APIKey string
}

// S3Config holds AWS S3 configuration
type S3Config struct {
	Bucket          string
	Region          string
	AccessKeyID     string
	SecretAccessKey string
}

// StorageConfig holds file storage configuration
type StorageConfig struct {
	Type          string // "local" or "s3"
	MediaDir      string // local directory for file storage
	PublicURLBase string // base URL for fetchable media URLs (e.g. https://bucket.s3.region.amazonaws.com or https://api.example.com/public/media/file)
}

// GitHubConfig holds GitHub integration configuration
type GitHubConfig struct {
	WebhookSecret     string
	OAuthClientID     string
	OAuthClientSecret string
}

// KafkaConfig holds Kafka configuration
type KafkaConfig struct {
	Brokers       string
	ConsumerGroup string
}

// BrokerList splits Brokers on commas, trims each item and drops empty ones.
func (k KafkaConfig) BrokerList() []string {
	brokers := make([]string, 0)
	for _, item := range strings.Split(k.Brokers, ",") {
		if item = strings.TrimSpace(item); item != "" {
			brokers = append(brokers, item)
		}
	}
	return brokers
}

// PlatformsConfig holds social media platform API credentials
type PlatformsConfig struct {
	XAPIKey            string
	XAPISecret         string
	LinkedInClientID   string
	LinkedInSecret     string
	MetaAppID          string
	MetaAppSecret      string
	ThreadsAppID       string
	ThreadsAppSecret   string
	ThreadsAccessToken string
	TikTokClientKey    string
	TikTokClientSecret string
	PinterestAppID     string
	PinterestAppSecret string
}

// ExternalURLsConfig holds optional overrides for upstream API base URLs.
// Used by integration tests to point clients at httptest.Server instances.
// All fields default to the canonical production URL when empty.
type ExternalURLsConfig struct {
	// Google OAuth
	GoogleOAuthTokenURL string // default: https://oauth2.googleapis.com/token
	GoogleUserInfoURL   string // default: https://www.googleapis.com/oauth2/v3/userinfo

	// GitHub
	GitHubAPIBase       string // default: https://api.github.com
	GitHubOAuthTokenURL string // default: https://github.com/login/oauth/access_token

	// Platform API clients
	XAPIBase           string // default: https://api.x.com
	LinkedInAPIBase    string // default: https://api.linkedin.com
	BlueskyPDSHost     string // default: https://bsky.social
	FacebookGraphBase  string // default: https://graph.facebook.com
	InstagramGraphBase string // default: https://graph.facebook.com  (same host as FB)
	ThreadsAPIBase     string // default: https://graph.threads.net
	TikTokAPIBase      string // default: https://open.tiktokapis.com
	PinterestAPIBase   string // default: https://api.pinterest.com

	// OAuth token exchange URLs (overridable for integration tests)
	FacebookOAuthTokenURL  string // default: https://graph.facebook.com/v21.0/oauth/access_token
	InstagramOAuthTokenURL string // default: https://graph.facebook.com/v21.0/oauth/access_token
	TikTokOAuthTokenURL    string // default: https://open.tiktokapis.com/v2/oauth/token/
	PinterestOAuthTokenURL string // default: https://api.pinterest.com/v5/oauth/token
}

// Load reads and validates all required environment variables
func Load() (*Config, error) {
	goEnv, err := platformconfig.LoadEnv()
	if err != nil {
		return nil, err
	}

	cfg := &Config{}

	// Database configuration
	pool := platformconfig.PoolSize{MaxOpen: 25, MaxIdle: 5}
	if cfg.Database, err = platformconfig.LoadDatabase(pool, pool); err != nil {
		return nil, err
	}

	// Auth configuration
	if cfg.Auth.JWTSecret, err = platformconfig.RequireEnv("AUTH_JWT_SECRET"); err != nil {
		return nil, err
	}
	if cfg.Auth.GoogleClientID, err = platformconfig.RequireEnv("AUTH_GOOGLE_OAUTH_CLIENT_ID"); err != nil {
		return nil, err
	}
	if cfg.Auth.GoogleClientSecret, err = platformconfig.RequireEnv("AUTH_GOOGLE_OAUTH_CLIENT_SECRET"); err != nil {
		return nil, err
	}
	if cfg.Auth.GoogleRedirectURI, err = platformconfig.RequireEnv("AUTH_GOOGLE_REDIRECT_URI"); err != nil {
		return nil, err
	}

	// Admin emails (optional — empty list means admin feature disabled)
	if raw := platformconfig.GetEnvWithDefault("ADMIN_EMAILS", ""); raw != "" {
		for _, e := range strings.Split(raw, ",") {
			if trimmed := strings.TrimSpace(e); trimmed != "" {
				cfg.Auth.AdminEmails = append(cfg.Auth.AdminEmails, trimmed)
			}
		}
	}

	// Services configuration
	if cfg.Services.StripeSecretKey, err = platformconfig.RequireEnv("PAYMENTS_STRIPE_SECRET_KEY"); err != nil {
		return nil, err
	}
	if cfg.Services.StripeWebhookSecret, err = platformconfig.RequireEnv("PAYMENTS_STRIPE_WEBHOOK_SECRET"); err != nil {
		return nil, err
	}
	if cfg.Services.ResendAPIKey, err = platformconfig.RequireEnv("EMAIL_RESEND_API_KEY"); err != nil {
		return nil, err
	}
	if cfg.Services.DefaultEmailSender, err = platformconfig.RequireEnv("EMAIL_SENDER_ADDRESS"); err != nil {
		return nil, err
	}
	if cfg.Services.WebAppURI, err = platformconfig.RequireEnv("APP_WEBAPP_URI"); err != nil {
		return nil, err
	}
	if cfg.Services.ProductName, err = platformconfig.RequireEnv("APP_PRODUCT_NAME"); err != nil {
		return nil, err
	}

	// Server configuration
	serverPort, err := platformconfig.RequireEnv("APP_SERVER_PORT")
	if err != nil {
		return nil, err
	}
	cfg.Server.Port, err = strconv.Atoi(serverPort)
	if err != nil {
		return nil, fmt.Errorf("failed to parse APP_SERVER_PORT: %w", err)
	}

	// Gemini configuration (optional in dev)
	cfg.Gemini.APIKey = platformconfig.GetEnvWithDefault("AI_GEMINI_API_KEY", "")

	// S3 configuration (optional in dev)
	cfg.S3.Bucket = platformconfig.GetEnvWithDefault("STORAGE_S3_BUCKET", "")
	cfg.S3.Region = platformconfig.GetEnvWithDefault("STORAGE_S3_REGION", "us-east-1")
	cfg.S3.AccessKeyID = platformconfig.GetEnvWithDefault("STORAGE_S3_ACCESS_KEY_ID", "")
	cfg.S3.SecretAccessKey = platformconfig.GetEnvWithDefault("STORAGE_S3_SECRET_ACCESS_KEY", "")

	// Storage configuration
	cfg.Storage.Type = platformconfig.GetEnvWithDefault("STORAGE_TYPE", "local")
	cfg.Storage.MediaDir = platformconfig.GetEnvWithDefault("MEDIA_DIR", "./media-uploads")
	cfg.Storage.PublicURLBase = platformconfig.GetEnvWithDefault("STORAGE_PUBLIC_URL_BASE", "")

	// GitHub configuration (optional in dev)
	cfg.GitHub.WebhookSecret = platformconfig.GetEnvWithDefault("SOCIAL_GITHUB_WEBHOOK_SECRET", "")
	cfg.GitHub.OAuthClientID = platformconfig.GetEnvWithDefault("AUTH_GITHUB_OAUTH_CLIENT_ID", "")
	cfg.GitHub.OAuthClientSecret = platformconfig.GetEnvWithDefault("AUTH_GITHUB_OAUTH_CLIENT_SECRET", "")

	// Kafka configuration
	cfg.Kafka.Brokers = platformconfig.GetEnvWithDefault("EVENTS_BROKERS", "localhost:9092")
	cfg.Kafka.ConsumerGroup = platformconfig.GetEnvWithDefault("EVENTS_CONSUMER_GROUP", "growth-tools-consumers")

	// Platform API credentials (all optional — empty means platform not configured)
	cfg.Platforms.XAPIKey = platformconfig.GetEnvWithDefault("SOCIAL_X_API_KEY", "")
	cfg.Platforms.XAPISecret = platformconfig.GetEnvWithDefault("SOCIAL_X_API_SECRET", "")
	cfg.Platforms.LinkedInClientID = platformconfig.GetEnvWithDefault("SOCIAL_LINKEDIN_CLIENT_ID", "")
	cfg.Platforms.LinkedInSecret = platformconfig.GetEnvWithDefault("SOCIAL_LINKEDIN_CLIENT_SECRET", "")
	cfg.Platforms.MetaAppID = platformconfig.GetEnvWithDefault("SOCIAL_META_APP_ID", "")
	cfg.Platforms.MetaAppSecret = platformconfig.GetEnvWithDefault("SOCIAL_META_APP_SECRET", "")
	cfg.Platforms.ThreadsAppID = platformconfig.GetEnvWithDefault("SOCIAL_THREADS_APP_ID", "")
	cfg.Platforms.ThreadsAppSecret = platformconfig.GetEnvWithDefault("SOCIAL_THREADS_APP_SECRET", "")
	cfg.Platforms.ThreadsAccessToken = platformconfig.GetEnvWithDefault("SOCIAL_THREADS_ACCESS_TOKEN", "")
	cfg.Platforms.TikTokClientKey = platformconfig.GetEnvWithDefault("SOCIAL_TIKTOK_CLIENT_KEY", "")
	cfg.Platforms.TikTokClientSecret = platformconfig.GetEnvWithDefault("SOCIAL_TIKTOK_CLIENT_SECRET", "")
	cfg.Platforms.PinterestAppID = platformconfig.GetEnvWithDefault("SOCIAL_PINTEREST_APP_ID", "")
	cfg.Platforms.PinterestAppSecret = platformconfig.GetEnvWithDefault("SOCIAL_PINTEREST_APP_SECRET", "")

	// External URL overrides (for integration tests; empty = production)
	cfg.ExternalURLs.GoogleOAuthTokenURL = platformconfig.GetEnvWithDefault("GOOGLE_OAUTH_TOKEN_URL", "https://oauth2.googleapis.com/token")
	cfg.ExternalURLs.GoogleUserInfoURL = platformconfig.GetEnvWithDefault("GOOGLE_USERINFO_URL", "https://www.googleapis.com/oauth2/v3/userinfo")
	cfg.ExternalURLs.GitHubAPIBase = platformconfig.GetEnvWithDefault("GITHUB_API_BASE", "https://api.github.com")
	cfg.ExternalURLs.GitHubOAuthTokenURL = platformconfig.GetEnvWithDefault("GITHUB_OAUTH_TOKEN_URL", "https://github.com/login/oauth/access_token")
	cfg.ExternalURLs.XAPIBase = platformconfig.GetEnvWithDefault("X_API_BASE", "https://api.x.com")
	cfg.ExternalURLs.LinkedInAPIBase = platformconfig.GetEnvWithDefault("LINKEDIN_API_BASE", "https://api.linkedin.com")
	cfg.ExternalURLs.BlueskyPDSHost = platformconfig.GetEnvWithDefault("BLUESKY_PDS_HOST", "https://bsky.social")
	cfg.ExternalURLs.FacebookGraphBase = platformconfig.GetEnvWithDefault("FACEBOOK_GRAPH_BASE", "https://graph.facebook.com")
	cfg.ExternalURLs.InstagramGraphBase = platformconfig.GetEnvWithDefault("INSTAGRAM_GRAPH_BASE", "https://graph.facebook.com")
	cfg.ExternalURLs.ThreadsAPIBase = platformconfig.GetEnvWithDefault("THREADS_API_BASE", "https://graph.threads.net")
	cfg.ExternalURLs.TikTokAPIBase = platformconfig.GetEnvWithDefault("TIKTOK_API_BASE", "https://open.tiktokapis.com")
	cfg.ExternalURLs.PinterestAPIBase = platformconfig.GetEnvWithDefault("PINTEREST_API_BASE", "https://api.pinterest.com")
	cfg.ExternalURLs.FacebookOAuthTokenURL = platformconfig.GetEnvWithDefault("FACEBOOK_OAUTH_TOKEN_URL", "https://graph.facebook.com/v21.0/oauth/access_token")
	cfg.ExternalURLs.InstagramOAuthTokenURL = platformconfig.GetEnvWithDefault("INSTAGRAM_OAUTH_TOKEN_URL", "https://graph.facebook.com/v21.0/oauth/access_token")
	cfg.ExternalURLs.TikTokOAuthTokenURL = platformconfig.GetEnvWithDefault("TIKTOK_OAUTH_TOKEN_URL", "https://open.tiktokapis.com/v2/oauth/token/")
	cfg.ExternalURLs.PinterestOAuthTokenURL = platformconfig.GetEnvWithDefault("PINTEREST_OAUTH_TOKEN_URL", "https://api.pinterest.com/v5/oauth/token")

	cfg.Env = goEnv
	if cfg.Observability, err = platformconfig.LoadObservability("base-server"); err != nil {
		return nil, err
	}

	return cfg, nil
}
