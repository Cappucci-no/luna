package preset_test

import (
	"fmt"
	"github.com/Cappucci-no/luna/config"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Cappucci-no/luna/config/preset"
)

func TestDefault(t *testing.T) {
	want := &preset.Config{
		App: preset.App{
			Name:     "Luna",
			Env:      preset.Production,
			URL:      "http://localhost",
			Cipher:   preset.AES256CBC,
			BasePath: ".",
		},
		Server: preset.Server{
			Host:            "127.0.0.1",
			Port:            8000,
			ShutdownTimeout: 20 * time.Second,
			MaxFileUploads:  20,
			MaxInputVars:    1000,
			MaxConnections:  8192,
			BodyTimeout:     60 * time.Second,
		},
		Session: preset.Session{
			Driver:   "cookie",
			Table:    "sessions",
			Lottery:  preset.Odds(2, 100),
			Lifetime: 2 * time.Hour,
			Cookie:   "luna_session",
			Path:     "/",
			Secure:   preset.SecureAuto,
			HTTPOnly: true,
			SameSite: http.SameSiteLaxMode,
		},
		Database: preset.Database{MaxConnections: 10, TimePrecision: time.Microsecond},
		Cache: preset.Cache{
			Store: "memory", Prefix: "luna_cache_", Table: "cache", LockTable: "cache_locks",
			RedisConnection: "cache", RedisLockConnection: "default", FailoverStores: []string{"database", "memory"},
		},
		Log:      preset.Log{Level: slog.LevelInfo, Format: "text", Channels: []preset.LogChannel{{Name: "stderr"}}, Days: 14},
		Inertia:  preset.Inertia{SSRURL: "http://127.0.0.1:13714"},
		Features: preset.Features{Table: "features"},
		Broadcasting: preset.Broadcasting{
			Connection: "discard",
			Connections: map[string]preset.BroadcastConnection{
				"reverb":  {Driver: "reverb", URL: "http://localhost:8080"},
				"log":     {Driver: "log"},
				"discard": {Driver: "discard"},
			},
		},
		Reverb: preset.Reverb{Host: "0.0.0.0", Port: 8080, MaxRequestSize: 10_000},

		Filesystems: preset.Filesystems{Default: "local", Disks: map[string]preset.Disk{
			"local":  preset.LocalDisk{Root: "storage/app/private", Mount: "/storage/private/local"},
			"public": preset.LocalDisk{Root: "storage/app/public", Mount: "/storage", Public: true},
		}},
		Mail: preset.Mail{
			Mailer:      "log",
			FromAddress: "hello@example.com",
			FromName:    "Luna",
			SES:         preset.SES{},
		},
		SMS:     preset.SMS{Sender: "log"},
		Hashing: preset.Hashing{Rounds: 12},
		Social:  preset.Social{MicrosoftTenant: "common"},
		Queue: preset.Queue{
			Default: "sync",
			Connections: map[string]preset.QueueConnection{
				"database": {Driver: "database", Table: "jobs", Queue: "default"},
				"sqs":      {Driver: "sqs", Queue: "default", SQS: preset.SQS{}},
				"redis":    {Driver: "redis", Connection: "default", Queue: "default"},
				"sync":     {Driver: "sync", Queue: "default"},
				"discard":  {Driver: "discard", Queue: "default"},
			},
			Failed:  preset.FailedJobs{Table: "failed_jobs"},
			Batches: preset.JobBatches{Table: "job_batches", JobsTable: "job_batch_jobs"},
		},
		Redis: preset.Redis{Connections: map[string]preset.RedisConnection{
			"default": {URL: "redis://127.0.0.1:6379"},
			"cache":   {URL: "redis://127.0.0.1:6379", DB: 1},
		}},
		Search: preset.Search{
			Engine: "database", DebounceFor: 5 * time.Second, MaxWait: time.Minute,
			Meilisearch: preset.Meilisearch{Host: "http://localhost:7700"},
			Typesense:   preset.Typesense{Host: "localhost", Port: 8108, Protocol: "http"},
			Turbopuffer: preset.Turbopuffer{Region: "gcp-us-central1"},
		},
		Tracing: preset.Tracing{Sampler: "parentbased_always_on", SamplerRatio: 1},
		Cloud:   preset.LaravelCloud{Socket: "unix:///tmp/cloud-init.sock"},
	}

	if diff := diff(want, preset.Default()); diff != "" {
		t.Errorf("Default() mismatch (-want +got):\n%s", diff)
	}
}

func TestDatabaseURLInterpretsCloudCredentialSpacesOnlyOnCloud(t *testing.T) {
	const url = "postgresql://app+user:two+words%2Bliteral@db.test/app+name?application_name=test+app@other"
	const normalized = "postgresql://app%20user:two%20words%2Bliteral@db.test/app+name?application_name=test+app@other"
	const sqlite = "sqlite://storage/data+set@old.sqlite"
	const noCredentials = "mysql://db.test/app+name?test=hi+there@other"

	for _, tt := range []struct{ name, cloud, input, want string }{
		{"cloud", "1", url, normalized},
		{"off cloud", "0", url, url},
		{"sqlite", "1", sqlite, sqlite},
		{"no credentials", "1", noCredentials, noCredentials},
	} {
		t.Run(tt.name, func(t *testing.T) {
			env := config.NewEnv(map[string]string{"LARAVEL_CLOUD": tt.cloud, "DATABASE_URL": tt.input, "DB_WRITE_URL": url})
			database := preset.FromEnv(env).Database
			if database.URL != tt.want || database.WriteURL != url {
				t.Errorf("URL = %q, WriteURL = %q; want %q, %q", database.URL, database.WriteURL, tt.want, url)
			}
		})
	}
}

func TestFromEnv(t *testing.T) {
	env := config.NewEnv(map[string]string{
		"APP_NAME":                     "Café Orders (EU)",
		"APP_ENV":                      "staging",
		"APP_DEBUG":                    "On",
		"APP_URL":                      "https://orders.test/",
		"APP_KEY":                      "base64:c2VjcmV0",
		"APP_PREVIOUS_KEYS":            "base64:b25l, base64:dHdv,",
		"APP_CIPHER":                   "AES-128-GCM",
		"APP_SIGNED_URL_IGNORE":        "utm_source,utm_medium",
		"APP_BASE_PATH":                "/srv/orders",
		"SERVER_HOST":                  "0.0.0.0",
		"SERVER_PORT":                  "9000",
		"SERVER_SHUTDOWN_TIMEOUT":      "5",
		"SERVER_MAX_FILE_UPLOADS":      "3",
		"SERVER_MAX_INPUT_VARS":        "50",
		"SERVER_MAX_CONNECTIONS":       "2048",
		"SERVER_BODY_TIMEOUT":          "45",
		"SESSION_DRIVER":               "File",
		"SESSION_CONNECTION":           "sessions",
		"SESSION_TABLE":                "web_sessions",
		"SESSION_LIFETIME":             "30",
		"SESSION_EXPIRE_ON_CLOSE":      "yes",
		"SESSION_ENCRYPT":              "1",
		"SESSION_PATH":                 "/app",
		"SESSION_DOMAIN":               ".orders.test",
		"SESSION_SECURE_COOKIE":        "false",
		"SESSION_HTTP_ONLY":            "off",
		"SESSION_SAME_SITE":            "Strict",
		"DATABASE_URL":                 "postgres://orders@db.internal/orders",
		"DB_MAX_CONNECTIONS":           "25",
		"DB_STICKY":                    "false",
		"DB_TIME_PRECISION":            "3",
		"CACHE_STORE":                  "Database",
		"DB_CACHE_CONNECTION":          "cache",
		"DB_CACHE_TABLE":               "app_cache",
		"DB_CACHE_LOCK_CONNECTION":     "locks",
		"DB_CACHE_LOCK_TABLE":          "app_cache_locks",
		"LOG_LEVEL":                    "warning",
		"LOG_FORMAT":                   "JSON",
		"LOG_CHANNEL":                  "Daily, stdout,",
		"LOG_DAILY_LEVEL":              "error",
		"LOG_STDOUT_FORMAT":            "Text",
		"LOG_STDERR_LEVEL":             "debug",
		"LOG_DAILY_DAYS":               "30",
		"INERTIA_SSR":                  "true",
		"INERTIA_SSR_URL":              "http://ssr.internal:13714/",
		"FEATURE_STORE":                "Memory",
		"DB_FEATURE_CONNECTION":        "flags",
		"DB_FEATURE_TABLE":             "app_features",
		"BROADCAST_CONNECTION":         "Reverb",
		"REVERB_APP_ID":                "orders",
		"REVERB_APP_KEY":               "orders-key",
		"REVERB_APP_SECRET":            "orders-secret",
		"REVERB_HOST":                  "::1",
		"REVERB_PORT":                  "6001",
		"REVERB_SCHEME":                "HTTPS",
		"FILESYSTEM_DISK":              "s3",
		"AWS_BUCKET":                   "acme-uploads",
		"AWS_DEFAULT_REGION":           "eu-west-1",
		"AWS_ENDPOINT":                 "https://objects.example.com",
		"AWS_USE_PATH_STYLE_ENDPOINT":  "true",
		"AWS_URL":                      "https://cdn.example.com",
		"AWS_ACCESS_KEY_ID":            "AKID",
		"AWS_SECRET_ACCESS_KEY":        "secret",
		"MAIL_MAILER":                  "SES",
		"MAIL_FROM_ADDRESS":            "orders@orders.test",
		"MAIL_LOGO_URL":                "https://orders.test/logo.png",
		"RESEND_API_KEY":               "re_123",
		"SES_CONFIGURATION_SET":        "transactional",
		"BCRYPT_ROUNDS":                "10",
		"GITHUB_CLIENT_ID":             "Iv1.8a61f9b3a7aba766",
		"GITHUB_CLIENT_SECRET":         "github-secret",
		"GITHUB_REDIRECT_URI":          "/login/github/callback",
		"GOOGLE_CLIENT_ID":             "only-an-id.apps.googleusercontent.com",
		"MICROSOFT_TENANT":             "organizations",
		"QUEUE_CONNECTION":             "sync",
		"DB_QUEUE_CONNECTION":          "jobs",
		"DB_QUEUE_TABLE":               "app_jobs",
		"DB_QUEUE":                     "orders",
		"DB_QUEUE_FAILED_CONNECTION":   "jobs",
		"DB_QUEUE_FAILED_TABLE":        "app_failed_jobs",
		"MAIL_QUEUE_CONNECTION":        "sync",
		"MAIL_QUEUE":                   "mail",
		"SMS_SENDER":                   "Telnyx",
		"SMS_FROM":                     "+15555550100",
		"SMS_QUEUE_CONNECTION":         "sync",
		"SMS_QUEUE":                    "sms",
		"TELNYX_API_KEY":               "KEY_SDK",
		"TELNYX_MESSAGING_PROFILE_ID":  "profile-1",
		"SLACK_BOT_USER_OAUTH_TOKEN":   "xoxb-classic",
		"SLACK_SIGNING_SECRET":         "shh",
		"SLACK_CLIENT_ID":              "123.456",
		"SLACK_CLIENT_SECRET":          "client-secret",
		"BROADCAST_QUEUE_CONNECTION":   "database",
		"BROADCAST_QUEUE":              "broadcasts",
		"REDIS_URL":                    "rediss://app:secret@redis.internal:6380",
		"SEARCH_ENGINE":                "Meilisearch",
		"SEARCH_PREFIX":                "orders_",
		"SEARCH_QUEUE":                 "true",
		"MEILISEARCH_HOST":             "https://search.orders.test",
		"MEILISEARCH_KEY":              "meili-key",
		"MEILISEARCH_EMBEDDER":         "default",
		"TYPESENSE_EMBEDDING_MODEL":    "ts/all-MiniLM-L12-v2",
		"TURBOPUFFER_EMBEDDING_MODEL":  "nvidia/nemotron-3-embed-8b",
		"TYPESENSE_HOST":               "typesense.orders.test",
		"TYPESENSE_PORT":               "443",
		"TYPESENSE_PROTOCOL":           "https",
		"TYPESENSE_API_KEY":            "typesense-key",
		"TURBOPUFFER_API_KEY":          "tpuf-key",
		"TURBOPUFFER_REGION":           "aws-eu-central-1",
		"REDIS_DB":                     "3",
		"REDIS_CACHE_DB":               "4",
		"REDIS_CACHE_CONNECTION":       "values",
		"REDIS_CACHE_LOCK_CONNECTION":  "locks",
		"CACHE_FAILOVER_STORES":        "Redis, database",
		"REDIS_QUEUE_CONNECTION":       "queues",
		"REDIS_QUEUE":                  "emails",
		"SQS_PREFIX":                   "https://sqs.eu-west-1.amazonaws.com/123456789012",
		"SQS_SUFFIX":                   "-production",
		"SQS_QUEUE":                    "emails",
		"SQS_OVERFLOW_ENABLED":         "true",
		"CLOUD_QUEUE_OVERFLOW_ENABLED": "true",
		"LARAVEL_CLOUD_LOG_SOCKET":     "unix:///run/cloud-events.sock",
		"LARAVEL_CLOUD_MANAGED_QUEUES_CONFIG": `{"driver":"cloud","connection":{"driver":"sqs","region":"us-east-2",
			"prefix":"https://sqs.us-east-2.amazonaws.com/1234567","suffix":"-env-8280","queue":"default"},
			"queues":{"default":{},"emails":{}},"agent":{"enabled":true}}`,
	})

	want := &preset.Config{
		App: preset.App{
			Name:            "Café Orders (EU)",
			Env:             preset.Staging,
			Debug:           true,
			URL:             "https://orders.test",
			Key:             "base64:c2VjcmV0",
			PreviousKeys:    []string{"base64:b25l", "base64:dHdv"},
			Cipher:          preset.AES128GCM,
			SignedURLIgnore: []string{"utm_source", "utm_medium"},
			BasePath:        "/srv/orders",
		},
		Server: preset.Server{
			Host:            "0.0.0.0",
			Port:            9000,
			ShutdownTimeout: 5 * time.Second,
			MaxFileUploads:  3,
			MaxInputVars:    50,
			MaxConnections:  2048,
			BodyTimeout:     45 * time.Second,
		},
		Session: preset.Session{
			Driver:        "file",
			Connection:    "sessions",
			Table:         "web_sessions",
			Lottery:       preset.Odds(2, 100),
			Lifetime:      30 * time.Minute,
			ExpireOnClose: true,
			Encrypt:       true,
			Cookie:        "caf_orders_eu_session",
			Path:          "/app",
			Domain:        ".orders.test",
			Secure:        preset.SecureNever,
			SameSite:      http.SameSiteStrictMode,
		},
		Database: preset.Database{URL: "postgres://orders@db.internal/orders", MaxConnections: 25, Sticky: preset.NeverSticky, TimePrecision: time.Millisecond},
		Cache: preset.Cache{
			Store: "database", Connection: "cache", Prefix: "caf_orders_eu_cache_", Table: "app_cache", LockConnection: "locks", LockTable: "app_cache_locks",
			RedisConnection: "values", RedisLockConnection: "locks", FailoverStores: []string{"redis", "database"},
		},
		Log: preset.Log{
			Level:    slog.LevelWarn,
			Format:   "json",
			Channels: []preset.LogChannel{{Name: "daily", Level: slog.LevelError}, {Name: "stdout", Format: "text"}},
			Days:     30,
		},
		Inertia:  preset.Inertia{SSR: true, SSRURL: "http://ssr.internal:13714"},
		Features: preset.Features{Store: "memory", Connection: "flags", Table: "app_features"},
		Broadcasting: preset.Broadcasting{
			Connection: "reverb",
			Connections: map[string]preset.BroadcastConnection{
				"reverb":  {Driver: "reverb", AppID: "orders", Key: "orders-key", Secret: "orders-secret", URL: "https://[::1]:6001"},
				"log":     {Driver: "log"},
				"discard": {Driver: "discard"},
			},
			QueueConnection: "database",
			Queue:           "broadcasts",
		},
		Reverb: preset.Reverb{
			Host: "0.0.0.0", Port: 8080, MaxRequestSize: 10_000,
			Apps: []preset.ReverbApp{preset.NewReverbApp("orders", "orders-key", "orders-secret")},
		},

		Filesystems: preset.Filesystems{Default: "s3", Disks: map[string]preset.Disk{
			"local":  preset.LocalDisk{Root: "storage/app/private", Mount: "/storage/private/local"},
			"public": preset.LocalDisk{Root: "storage/app/public", Mount: "/storage", Public: true},
			"s3": preset.S3Disk{
				Bucket:      "acme-uploads",
				Region:      "eu-west-1",
				Endpoint:    "https://objects.example.com",
				PathStyle:   true,
				URL:         "https://cdn.example.com",
				Credentials: preset.AWSCredentials{AccessKeyID: "AKID", SecretAccessKey: "secret"},
			},
		}},
		Mail: preset.Mail{
			Mailer:          "ses",
			FromAddress:     "orders@orders.test",
			FromName:        "Café Orders (EU)",
			LogoURL:         "https://orders.test/logo.png",
			Resend:          preset.Resend{Key: "re_123"},
			SES:             preset.SES{Region: "eu-west-1", Credentials: preset.AWSCredentials{AccessKeyID: "AKID", SecretAccessKey: "secret"}, ConfigurationSet: "transactional"},
			QueueConnection: "sync",
			Queue:           "mail",
		},
		SMS: preset.SMS{
			Sender:          "telnyx",
			From:            "+15555550100",
			QueueConnection: "sync",
			Queue:           "sms",
			Telnyx:          preset.Telnyx{Key: "KEY_SDK", MessagingProfileID: "profile-1"},
		},
		Slack:   preset.Slack{BotToken: "xoxb-classic", SigningSecret: "shh", ClientID: "123.456", ClientSecret: "client-secret"},
		Hashing: preset.Hashing{Rounds: 10},
		Social: preset.Social{
			GitHub:          &preset.OAuthClient{ClientID: "Iv1.8a61f9b3a7aba766", ClientSecret: "github-secret", RedirectURI: "/login/github/callback"},
			MicrosoftTenant: "organizations",
		},
		Queue: preset.Queue{
			Default: "sync",
			Connections: map[string]preset.QueueConnection{
				"database": {Driver: "database", Connection: "jobs", Table: "app_jobs", Queue: "orders"},
				"sqs": {Driver: "sqs", Queue: "emails", SQS: preset.SQS{
					Region:      "eu-west-1",
					Prefix:      "https://sqs.eu-west-1.amazonaws.com/123456789012",
					Suffix:      "-production",
					Credentials: preset.AWSCredentials{AccessKeyID: "AKID", SecretAccessKey: "secret"},
					Overflow:    true,
				}},
				"cloud": {Driver: "cloud", Queue: "default", SQS: preset.SQS{
					Region:   "us-east-2",
					Prefix:   "https://sqs.us-east-2.amazonaws.com/1234567",
					Suffix:   "-env-8280",
					Overflow: true,
				}, Cloud: preset.Cloud{Agent: "/tmp/cloud-agent.sock", Events: "unix:///run/cloud-events.sock"}},
				"redis":   {Driver: "redis", Connection: "queues", Queue: "emails"},
				"sync":    {Driver: "sync", Queue: "default"},
				"discard": {Driver: "discard", Queue: "default"},
			},
			Failed:  preset.FailedJobs{Connection: "jobs", Table: "app_failed_jobs"},
			Batches: preset.JobBatches{Table: "job_batches", JobsTable: "job_batch_jobs"},
		},
		Redis: preset.Redis{Connections: map[string]preset.RedisConnection{
			"default": {URL: "rediss://app:secret@redis.internal:6380", DB: 3},
			"cache":   {URL: "rediss://app:secret@redis.internal:6380", DB: 4},
		}},
		Search: preset.Search{
			Engine: "meilisearch", Prefix: "orders_", Queue: true, DebounceFor: 5 * time.Second, MaxWait: time.Minute,
			Meilisearch: preset.Meilisearch{Host: "https://search.orders.test", Key: "meili-key", Embedder: preset.NamedEmbedder{Name: "default"}},
			Typesense:   preset.Typesense{Host: "typesense.orders.test", Port: 443, Protocol: "https", APIKey: "typesense-key", EmbeddingModel: "ts/all-MiniLM-L12-v2"},
			Turbopuffer: preset.Turbopuffer{APIKey: "tpuf-key", Region: "aws-eu-central-1", EmbeddingModel: "nvidia/nemotron-3-embed-8b"},
		},
		Tracing: preset.Tracing{Sampler: "parentbased_always_on", SamplerRatio: 1},
		Cloud: preset.LaravelCloud{
			Socket: "unix:///run/cloud-events.sock",
		},
	}

	if diff := diff(want, preset.FromEnv(env)); diff != "" {
		t.Errorf("FromEnv() mismatch (-want +got):\n%s", diff)
	}
	if err := env.Err(); err != nil {
		t.Errorf("Err() = %v, want nil", err)
	}
}

func TestReverbReadsTheServerAndOneApplication(t *testing.T) {
	env := config.NewEnv(map[string]string{
		"APP_BASE_PATH":                        "/srv/chat",
		"REVERB_SERVER_HOST":                   "127.0.0.1",
		"REVERB_SERVER_PORT":                   "9090",
		"REVERB_SERVER_PATH":                   "/ws",
		"REVERB_SERVER_TLS_CERT":               "certs/localhost.pem",
		"REVERB_APP_ID":                        "app-1",
		"REVERB_APP_KEY":                       "key",
		"REVERB_APP_SECRET":                    "secret",
		"REVERB_APP_ALLOWED_ORIGINS":           "localhost, *.test",
		"REVERB_APP_PING_INTERVAL":             "15",
		"REVERB_APP_MAX_CONNECTIONS":           "100",
		"REVERB_APP_ACCEPT_CLIENT_EVENTS_FROM": "all",
		"REVERB_APP_RATE_LIMITING_ENABLED":     "true",
		"REVERB_APP_RATE_LIMIT_MAX_ATTEMPTS":   "5",
	})

	app := preset.NewReverbApp("app-1", "key", "secret")
	app.AllowedOrigins = []string{"localhost", "*.test"}
	app.PingInterval = 15 * time.Second
	app.MaxConnections = 100
	app.ClientEvents = preset.ClientEventsFromAll
	app.RateLimit = &preset.ReverbRateLimit{MaxAttempts: 5, Decay: time.Minute}
	want := preset.Reverb{
		Host:           "127.0.0.1",
		Port:           9090,
		Path:           "/ws",
		MaxRequestSize: 10_000,
		TLSCertificate: "certs/localhost.pem",
		Apps:           []preset.ReverbApp{app},
	}
	if diff := diff(want, preset.FromEnv(env).Reverb); diff != "" || env.Err() != nil {
		t.Errorf("Reverb mismatch (-want +got):\n%s\nErr() = %v", diff, env.Err())
	}

	// Without an ID there's no application, and an invalid setting keeps its
	// default.
	env = config.NewEnv(map[string]string{"REVERB_APP_KEY": "key"})
	if apps := preset.FromEnv(env).Reverb.Apps; apps != nil {
		t.Errorf("Apps = %v, want none without REVERB_APP_ID", apps)
	}
	env = config.NewEnv(map[string]string{
		"REVERB_APP_ID":                        "app",
		"REVERB_APP_ACCEPT_CLIENT_EVENTS_FROM": "everyone",
		"REVERB_APP_PING_INTERVAL":             "0",
	})
	invalid := preset.FromEnv(env).Reverb.Apps[0]
	if invalid.ClientEvents != preset.ClientEventsFromMembers || invalid.PingInterval != time.Minute {
		t.Errorf("invalid settings changed the application: %+v", invalid)
	}
	for _, want := range []string{
		`REVERB_APP_ACCEPT_CLIENT_EVENTS_FROM is set to "everyone", which isn't all, members, or none`,
		`REVERB_APP_PING_INTERVAL is set to "0", which isn't a whole number of seconds from 1 up`,
	} {
		if err := env.Err(); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("Err() = %v, want it to contain %q", err, want)
		}
	}
}

func TestInvalidSettingsKeepTheirDefaultsAndAreAllReported(t *testing.T) {
	env := config.NewEnv(map[string]string{
		"APP_DEBUG":         "maybe",
		"APP_CIPHER":        "des-ede3",
		"SERVER_PORT":       "70000",
		"SESSION_LIFETIME":  "-5",
		"SESSION_SAME_SITE": "loose",
		"LOG_LEVEL":         "verbose",
		"LOG_CHANNEL":       "stderr,slack",
		"BCRYPT_ROUNDS":     "40",
		"DB_TIME_PRECISION": "9",
	})

	cfg := preset.FromEnv(env)
	if cfg.App.Debug || cfg.Server.Port != 8000 || cfg.Session.Lifetime != 2*time.Hour || cfg.Session.SameSite != http.SameSiteLaxMode || cfg.Hashing.Rounds != 12 {
		t.Errorf("invalid settings changed the configuration: %+v", cfg)
	}

	err := env.Err()
	if err == nil {
		t.Fatal("Err() = nil, want every invalid setting")
	}
	for _, want := range []string{
		`config: APP_DEBUG is set to "maybe", which isn't true or false`,
		`config: DB_TIME_PRECISION is set to "9", which isn't a number of fractional digits from 0 to 6`,
		`config: APP_CIPHER is set to "des-ede3", which isn't a supported cipher`,
		`config: SERVER_PORT is set to "70000", which isn't a port from 1 to 65535`,
		`config: SESSION_LIFETIME is set to "-5", which isn't a whole number of zero or more`,
		`config: SESSION_SAME_SITE is set to "loose", which isn't lax, strict, or none`,
		`config: LOG_LEVEL is set to "verbose", which isn't a log level`,
		`config: LOG_CHANNEL is set to "stderr,slack", which isn't a list of the log channels stderr, stdout, daily, and laravel-cloud-socket`,
		`config: BCRYPT_ROUNDS is set to "40", which isn't a whole number from 4 to 31`,
	} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("Err() = %v\nwant it to contain %q", err, want)
		}
	}
}

func TestBlankValuesCountAsUnset(t *testing.T) {
	for _, value := range []string{"", "null", "(null)", "NULL", "empty", "(empty)", `"null"`, `'(empty)'`, "  "} {
		env := config.NewEnv(map[string]string{"SESSION_DOMAIN": value})

		if got, ok := env.Lookup("SESSION_DOMAIN"); ok {
			t.Errorf("Lookup with %q = %q, want it unset", value, got)
		}
		if got := env.String("SESSION_DOMAIN", "fallback"); got != "fallback" {
			t.Errorf("String with %q = %q, want the fallback", value, got)
		}
	}
}

func TestLaravelCloud(t *testing.T) {
	tests := []struct {
		name string
		vars map[string]string
		want string
	}{
		{"cloud", map[string]string{"LARAVEL_CLOUD": "1", "PORT": "8080"}, "[::]:8080"},
		{"cloud with a host", map[string]string{"LARAVEL_CLOUD": "1", "PORT": "8080", "SERVER_HOST": "0.0.0.0"}, "0.0.0.0:8080"},
		{"cloud with a port", map[string]string{"LARAVEL_CLOUD": "1", "PORT": "8080", "SERVER_PORT": "9000"}, "[::]:9000"},
		{"cloud with an invalid PORT", map[string]string{"LARAVEL_CLOUD": "1", "PORT": "eighty"}, "[::]:8000"},
		{"PORT outside cloud", map[string]string{"PORT": "8080"}, "127.0.0.1:8000"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := config.NewEnv(tt.vars)

			server := preset.FromEnv(env).Server
			if got := net.JoinHostPort(server.Host, strconv.Itoa(server.Port)); got != tt.want {
				t.Errorf("the server listens on %q, want %q", got, tt.want)
			}
			if err := env.Err(); err != nil {
				t.Errorf("Err() = %v, want nil", err)
			}
		})
	}
}

func TestReadEnvReadsDotenvBeneathTheProcessEnvironment(t *testing.T) {
	dir := t.TempDir()
	dotenv := "APP_NAME=\"Orders\"\nAPP_ENV=local\nSUPPORT_NAME=\"${APP_NAME} Support\"\n"
	if err := os.WriteFile(filepath.Join(dir, ".env"), []byte(dotenv), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("APP_ENV", "testing")

	env := config.ReadEnv(dir)
	cfg := preset.FromEnv(env)
	if err := env.Err(); err != nil {
		t.Fatal(err)
	}
	if cfg.App.Name != "Orders" || cfg.App.Env != preset.Testing || cfg.Session.Cookie != "orders_session" {
		t.Errorf("FromEnv = name %q, env %q, cookie %q; want Orders, testing, orders_session", cfg.App.Name, cfg.App.Env, cfg.Session.Cookie)
	}
	if got := env.String("SUPPORT_NAME", ""); got != "Orders Support" {
		t.Errorf("SUPPORT_NAME = %q, want Orders Support", got)
	}
}

func TestExportKeepsVariablesTheProcessAlreadySet(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ".env"), []byte("LARAVEL_TEST_SET=dotenv\nLARAVEL_TEST_UNSET=dotenv\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LARAVEL_TEST_SET", "process")
	t.Setenv("LARAVEL_TEST_UNSET", "")
	os.Unsetenv("LARAVEL_TEST_UNSET")

	if err := config.ReadEnv(dir).Export(); err != nil {
		t.Fatal(err)
	}
	if got := os.Getenv("LARAVEL_TEST_SET"); got != "process" {
		t.Errorf("LARAVEL_TEST_SET = %q, want process", got)
	}
	if got := os.Getenv("LARAVEL_TEST_UNSET"); got != "dotenv" {
		t.Errorf("LARAVEL_TEST_UNSET = %q, want dotenv", got)
	}
}

func TestReadEnvWithoutDotenv(t *testing.T) {
	if err := config.ReadEnv(t.TempDir()).Err(); err != nil {
		t.Errorf("ReadEnv without a .env: %v", err)
	}
}

func TestReadEnvReportsADotenvThatCantBeParsed(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ".env"), []byte("APP_NAME=Orders\nnot a variable\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	env := config.ReadEnv(dir)
	cfg := preset.FromEnv(env)
	if err := env.Err(); err == nil || !strings.Contains(err.Error(), filepath.Join(dir, ".env")) {
		t.Errorf("Err() = %v, want it to name the file", err)
	}
	if cfg.App.Name != "Luna" {
		t.Errorf("Name = %q, want a .env with a mistake to set nothing", cfg.App.Name)
	}
}

func TestPathsResolveBeneathTheBasePath(t *testing.T) {
	app := preset.App{BasePath: "/srv/orders"}

	if got, want := app.StoragePath("app", "invoices", "1234.pdf"), filepath.Join("/srv/orders", "storage", "app", "invoices", "1234.pdf"); got != want {
		t.Errorf("StoragePath = %q, want %q", got, want)
	}
	if got, want := app.PublicPath("images/logo.svg"), filepath.Join("/srv/orders", "public", "images", "logo.svg"); got != want {
		t.Errorf("PublicPath = %q, want %q", got, want)
	}
	if got, want := app.PublicPath(), filepath.Join("/srv/orders", "public"); got != want {
		t.Errorf("PublicPath() = %q, want %q", got, want)
	}
}

func TestMeilisearchEmbeddersComeFromOneKindOfVariable(t *testing.T) {
	for _, tt := range []struct {
		vars map[string]string
		want preset.MeilisearchEmbedder
		err  string
	}{
		{map[string]string{}, nil, ""},
		{map[string]string{"MEILISEARCH_EMBEDDER": "posts"}, preset.NamedEmbedder{Name: "posts"}, ""},
		{map[string]string{"MEILISEARCH_EMBEDDING_SOURCE": "huggingFace", "MEILISEARCH_EMBEDDING_MODEL": "BAAI/bge-small-en-v1.5", "MEILISEARCH_EMBEDDING_API_KEY": "ignored"}, preset.HuggingFaceEmbedder{Model: "BAAI/bge-small-en-v1.5"}, ""},
		{map[string]string{"MEILISEARCH_EMBEDDING_SOURCE": "openAi", "MEILISEARCH_EMBEDDING_MODEL": "text-embedding-3-small", "MEILISEARCH_EMBEDDING_API_KEY": "sk-test"}, preset.OpenAIEmbedder{Model: "text-embedding-3-small", APIKey: "sk-test"}, ""},
		{map[string]string{"MEILISEARCH_EMBEDDING_SOURCE": "ollama"}, nil, `config: MEILISEARCH_EMBEDDING_SOURCE is set to "ollama", which isn't an embedding source: use huggingFace or openAi`},
		{map[string]string{"MEILISEARCH_EMBEDDING_SOURCE": "huggingFace"}, nil, `config: MEILISEARCH_EMBEDDING_SOURCE is set to "huggingFace", but MEILISEARCH_EMBEDDING_MODEL isn't set: name the model to embed with, such as BAAI/bge-small-en-v1.5`},
		{map[string]string{"MEILISEARCH_EMBEDDING_SOURCE": "openAi", "MEILISEARCH_EMBEDDING_MODEL": "text-embedding-3-small"}, nil, `config: MEILISEARCH_EMBEDDING_SOURCE is set to "openAi", but MEILISEARCH_EMBEDDING_API_KEY isn't set: set it to the OpenAI API key that Meilisearch embeds with`},
		{map[string]string{"MEILISEARCH_EMBEDDER": "posts", "MEILISEARCH_EMBEDDING_SOURCE": "openAi"}, nil, "config: MEILISEARCH_EMBEDDER and MEILISEARCH_EMBEDDING_SOURCE are both set, but Meilisearch embeds with one embedder: set MEILISEARCH_EMBEDDER to use an embedder you set up in each index's settings, or MEILISEARCH_EMBEDDING_SOURCE to have search:index set one up"},
	} {
		env := config.NewEnv(tt.vars)
		got := preset.FromEnv(env).Search.Meilisearch.Embedder
		if got != tt.want {
			t.Errorf("%v read the embedder %#v, want %#v", tt.vars, got, tt.want)
		}
		if err := env.Err(); fmt.Sprint(err) != tt.err && (err != nil || tt.err != "") {
			t.Errorf("%v reported %v, want %q", tt.vars, err, tt.err)
		}
	}
}

func TestTelnyxKeyWinsOverTelnyxAPIKey(t *testing.T) {
	cfg := preset.FromEnv(config.NewEnv(map[string]string{"TELNYX_KEY": "KEY_LARAVEL", "TELNYX_API_KEY": "KEY_SDK"}))

	if cfg.SMS.Telnyx.Key != "KEY_LARAVEL" {
		t.Errorf("the Telnyx key is %q, want TELNYX_KEY's KEY_LARAVEL", cfg.SMS.Telnyx.Key)
	}
}

func TestSlackBotTokenWinsOverTheClassicVariable(t *testing.T) {
	cfg := preset.FromEnv(config.NewEnv(map[string]string{"SLACK_BOT_TOKEN": "xoxb-new", "SLACK_BOT_USER_OAUTH_TOKEN": "xoxb-classic"}))

	if cfg.Slack.BotToken != "xoxb-new" {
		t.Errorf("the bot token is %q, want SLACK_BOT_TOKEN's xoxb-new", cfg.Slack.BotToken)
	}
}

func TestLaravelCloudBucketsBecomeDisks(t *testing.T) {
	env := config.NewEnv(map[string]string{
		"FILESYSTEM_DISK": "local",
		"AWS_BUCKET":      "acme-uploads",
		"LARAVEL_CLOUD_DISK_CONFIG": `[{"disk":"s3","access_key_id":"key-1","access_key_secret":"secret-1","bucket":"fls-private",
			"url":null,"endpoint":"https://account.r2.cloudflarestorage.com","is_default":true},
			{"disk":"avatars","access_key_id":"key-2","access_key_secret":"secret-2","bucket":"fls-public",
			"url":"https://fls-public.laravel.cloud","endpoint":"https://account.r2.cloudflarestorage.com",
			"region":"eu","is_default":false,"credentials":null}]`,
	})

	got := preset.FromEnv(env).Filesystems
	want := preset.Filesystems{Default: "s3", Disks: map[string]preset.Disk{
		"local":  preset.LocalDisk{Root: "storage/app/private", Mount: "/storage/private/local"},
		"public": preset.LocalDisk{Root: "storage/app/public", Mount: "/storage", Public: true},
		"s3": preset.CloudDisk{
			Bucket:      "fls-private",
			Endpoint:    "https://account.r2.cloudflarestorage.com",
			Credentials: preset.AWSCredentials{AccessKeyID: "key-1", SecretAccessKey: "secret-1"},
		},
		"avatars": preset.CloudDisk{
			Bucket:      "fls-public",
			Endpoint:    "https://account.r2.cloudflarestorage.com",
			Region:      "eu",
			Credentials: preset.AWSCredentials{AccessKeyID: "key-2", SecretAccessKey: "secret-2"},
			URL:         "https://fls-public.laravel.cloud",
		},
	}}
	if diff := diff(want, got); diff != "" {
		t.Errorf("Filesystems (-want +got):\n%s", diff)
	}
	if err := env.Err(); err != nil {
		t.Errorf("Err = %v", err)
	}
}

func TestInvalidLaravelCloudBucketsAddNoDisks(t *testing.T) {
	for _, described := range []string{`[{"disk":"s3"}]`, `{"disk":"s3"}`} {
		env := config.NewEnv(map[string]string{"AWS_BUCKET": "acme-uploads", "LARAVEL_CLOUD_DISK_CONFIG": described})

		got := preset.FromEnv(env).Filesystems
		if _, ok := got.Disks["s3"].(preset.S3Disk); !ok || got.Default != "local" {
			t.Errorf("with %s, the s3 disk is %#v and the default %q, want the S3 disk and local", described, got.Disks["s3"], got.Default)
		}
		if err := env.Err(); err == nil || !strings.Contains(err.Error(), "LARAVEL_CLOUD_DISK_CONFIG") || strings.Contains(err.Error(), described) {
			t.Errorf("with %s, Err = %v, want a problem naming the variable without quoting it", described, err)
		}
	}
}

func diff(want, got any) string {
	if reflect.DeepEqual(want, got) {
		return ""
	}

	return fmt.Sprintf("want: %#v\ngot:  %#v", want, got)
}

func TestLogLevelParsesPackageOverrides(t *testing.T) {
	env := config.NewEnv(map[string]string{"LOG_LEVEL": "warning,sms=debug,app/orders=info"})
	cfg := preset.FromEnv(env)
	if err := env.Err(); err != nil {
		t.Fatalf("FromEnv returned unexpected error: %v", err)
	}
	if cfg.Log.Level != slog.LevelWarn {
		t.Errorf("Level = %v, want warn", cfg.Log.Level)
	}
	if cfg.Log.Levels["sms"] != slog.LevelDebug || cfg.Log.Levels["app/orders"] != slog.LevelInfo {
		t.Errorf("Levels = %v, want sms=debug and app/orders=info", cfg.Log.Levels)
	}

	onlyPkg := config.NewEnv(map[string]string{"LOG_LEVEL": "sms=debug"})
	cfgOnly := preset.FromEnv(onlyPkg)
	if err := onlyPkg.Err(); err != nil {
		t.Fatalf("FromEnv returned unexpected error: %v", err)
	}
	if cfgOnly.Log.Level != slog.LevelInfo || cfgOnly.Log.Levels["sms"] != slog.LevelDebug {
		t.Errorf("Level = %v, Levels = %v", cfgOnly.Log.Level, cfgOnly.Log.Levels)
	}
}
