package preset_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/Cappucci-no/luna/config/preset"
)

// TestExportedStructFieldParity pins every exported struct field to the Laravel Go 0.x layout.
func TestExportedStructFieldParity(t *testing.T) {
	cases := []struct {
		name   string
		value  any
		fields []string
	}{
		{"AWSCredentials", preset.AWSCredentials{}, []string{"AccessKeyID", "SecretAccessKey", "SessionToken"}},
		{"App", preset.App{}, []string{"Name", "Env", "Debug", "URL", "Key", "PreviousKeys", "Cipher", "SignedURLIgnore", "BasePath", "Cloud"}},
		{"BroadcastConnection", preset.BroadcastConnection{}, []string{"Driver", "AppID", "Key", "Secret", "URL", "Timeout"}},
		{"Broadcasting", preset.Broadcasting{}, []string{"Connection", "Connections", "QueueConnection", "Queue"}},
		{"Cache", preset.Cache{}, []string{"Store", "Connection", "Prefix", "Table", "LockConnection", "LockTable", "RedisConnection", "RedisLockConnection", "FailoverStores"}},
		{"Cloud", preset.Cloud{}, []string{"Agent", "Events"}},
		{"CloudDisk", preset.CloudDisk{}, []string{"Bucket", "Endpoint", "Region", "Credentials", "URL"}},
		{"Config", preset.Config{}, []string{"App", "Server", "Session", "Database", "Cache", "Log", "Inertia", "Features", "Broadcasting", "Reverb", "Filesystems", "Mail", "SMS", "Slack", "Hashing", "Social", "Queue", "Redis", "Search", "Tracing", "Workflow", "Cloud"}},
		{"Connection", preset.Connection{}, []string{"URL", "MaxConnections", "WriteURL", "ReadHosts", "Sticky", "TimePrecision", "MaxLifetime", "Init", "Password"}},
		{"Database", preset.Database{}, []string{"Connection", "Default", "Connections"}},
		{"FailedJobs", preset.FailedJobs{}, []string{"Discard", "Connection", "Table"}},
		{"Features", preset.Features{}, []string{"Store", "Connection", "Table"}},
		{"Filesystems", preset.Filesystems{}, []string{"Default", "Disks"}},
		{"Hashing", preset.Hashing{}, []string{"Rounds"}},
		{"HuggingFaceEmbedder", preset.HuggingFaceEmbedder{}, []string{"Model"}},
		{"Inertia", preset.Inertia{}, []string{"SSR", "SSRURL", "DevTools", "DevToolsHosts"}},
		{"JobBatches", preset.JobBatches{}, []string{"Connection", "Table", "JobsTable"}},
		{"LaravelCloud", preset.LaravelCloud{}, []string{"Socket"}},
		{"LocalDisk", preset.LocalDisk{}, []string{"Root", "Mount", "Public"}},
		{"Log", preset.Log{}, []string{"Level", "Levels", "Format", "Channels", "Days"}},
		{"LogChannel", preset.LogChannel{}, []string{"Name", "Level", "Format"}},
		{"Mail", preset.Mail{}, []string{"Mailer", "FromAddress", "FromName", "LogoURL", "Failover", "Resend", "SES", "QueueConnection", "Queue"}},
		{"Meilisearch", preset.Meilisearch{}, []string{"Host", "Key", "Embedder"}},
		{"NamedEmbedder", preset.NamedEmbedder{}, []string{"Name"}},
		{"OAuthClient", preset.OAuthClient{}, []string{"ClientID", "ClientSecret", "RedirectURI"}},
		{"OpenAIEmbedder", preset.OpenAIEmbedder{}, []string{"Model", "APIKey"}},
		{"PasswordRequest", preset.PasswordRequest{}, []string{"Host", "Port", "Username"}},
		{"Queue", preset.Queue{}, []string{"Default", "Connections", "Failed", "Batches"}},
		{"QueueConnection", preset.QueueConnection{}, []string{"Driver", "Connection", "Table", "Queue", "BlockFor", "SQS", "Cloud"}},
		{"ReadThroughDisk", preset.ReadThroughDisk{}, []string{"Primary", "Fallback", "Promotion"}},
		{"Redis", preset.Redis{}, []string{"Connections"}},
		{"RedisConnection", preset.RedisConnection{}, []string{"URL", "DB", "Cluster"}},
		{"Resend", preset.Resend{}, []string{"Key"}},
		{"Reverb", preset.Reverb{}, []string{"Host", "Port", "Path", "MaxRequestSize", "TLSCertificate", "TLSKey", "Apps"}},
		{"ReverbApp", preset.ReverbApp{}, []string{"ID", "Key", "Secret", "AllowedOrigins", "PingInterval", "ActivityTimeout", "MaxMessageSize", "MaxConnections", "MaxChannelsPerConnection", "ClientEvents", "RateLimit"}},
		{"ReverbRateLimit", preset.ReverbRateLimit{}, []string{"MaxAttempts", "Decay", "Terminate"}},
		{"S3Disk", preset.S3Disk{}, []string{"Bucket", "Region", "Endpoint", "PathStyle", "URL", "Credentials", "ConnectTimeout", "Timeout"}},
		{"SES", preset.SES{}, []string{"Region", "Credentials", "ConfigurationSet", "Endpoint"}},
		{"SMS", preset.SMS{}, []string{"Sender", "From", "QueueConnection", "Queue", "Telnyx", "Senders"}},
		{"SQS", preset.SQS{}, []string{"Region", "Prefix", "Suffix", "Endpoint", "Credentials", "Overflow", "OverflowAlways", "OverflowStore"}},
		{"Search", preset.Search{}, []string{"Engine", "Prefix", "Queue", "DebounceFor", "MaxWait", "Meilisearch", "Typesense", "Turbopuffer"}},
		{"Server", preset.Server{}, []string{"Host", "Port", "ShutdownTimeout", "MaxFileUploads", "MaxInputVars", "MaxConnections", "BodyTimeout"}},
		{"Session", preset.Session{}, []string{"Driver", "Connection", "Table", "Lottery", "Lifetime", "ExpireOnClose", "Encrypt", "Cookie", "Path", "Domain", "Secure", "HTTPOnly", "SameSite"}},
		{"Slack", preset.Slack{}, []string{"BotToken", "SigningSecret", "ClientID", "ClientSecret", "Timeout"}},
		{"Social", preset.Social{}, []string{"Google", "GitHub", "GitHubURL", "Microsoft", "MicrosoftTenant"}},
		{"Telnyx", preset.Telnyx{}, []string{"Key", "MessagingProfileID", "From", "Endpoint", "Timeout"}},
		{"Tracing", preset.Tracing{}, []string{"Endpoint", "Headers", "ServiceName", "ResourceAttributes", "Sampler", "SamplerRatio", "IgnoreIncomingTraces"}},
		{"Turbopuffer", preset.Turbopuffer{}, []string{"APIKey", "Region", "EmbeddingModel"}},
		{"Typesense", preset.Typesense{}, []string{"Host", "Port", "Protocol", "APIKey", "EmbeddingModel"}},
		{"Workflow", preset.Workflow{}, []string{"Store", "Connection"}},
	}

	for _, tc := range cases {
		typ := reflect.TypeOf(tc.value)
		got := make([]string, 0, typ.NumField())
		for i := range typ.NumField() {
			field := typ.Field(i)
			if field.IsExported() {
				got = append(got, field.Name)
			}
		}
		if strings.Join(got, ",") != strings.Join(tc.fields, ",") {
			t.Errorf("%s fields = %v, want %v", tc.name, got, tc.fields)
		}
	}
}
