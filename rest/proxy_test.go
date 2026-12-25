package rest_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Cappucci-no/luna/rest"
)

func TestParseProxies(t *testing.T) {
	tests := []struct {
		name    string
		proxies []string
	}{
		{name: "empty"},
		{name: "blank entries", proxies: []string{"", "   ", "\t"}},
		{name: "ipv4 address", proxies: []string{"192.168.1.10"}},
		{name: "ipv6 address", proxies: []string{"2001:db8::1"}},
		{name: "ipv4 mapped address", proxies: []string{"::ffff:192.168.1.10"}},
		{name: "cidr with host bits", proxies: []string{"10.0.0.7/8"}},
		{name: "ipv4 and ipv6 cidr", proxies: []string{"192.168.1.0/24", "2001:db8::/32"}},
		{name: "whitespace around entries", proxies: []string{" 192.168.1.10 ", "\t10.0.0.0/8\n"}},
		{name: "wildcard", proxies: []string{"*"}},
		{name: "wildcard mixed with entries", proxies: []string{" * ", "10.0.0.1", ""}},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := rest.ParseProxies(test.proxies...)
			require.NoError(t, err)
		})
	}
}

func TestParseProxiesRejectsInvalid(t *testing.T) {
	tests := []struct {
		name      string
		proxies   []string
		wantError string
	}{
		{
			name:      "invalid address",
			proxies:   []string{"not-an-ip"},
			wantError: `rest: invalid trusted proxy "not-an-ip"`,
		},
		{
			name:      "invalid ipv4 address",
			proxies:   []string{"999.1.1.1"},
			wantError: `rest: invalid trusted proxy "999.1.1.1"`,
		},
		{
			name:      "host with port",
			proxies:   []string{"127.0.0.1:8080"},
			wantError: `rest: invalid trusted proxy "127.0.0.1:8080"`,
		},
		{
			name:      "invalid ipv4 cidr",
			proxies:   []string{"10.0.0.0/33"},
			wantError: `rest: invalid trusted proxy "10.0.0.0/33"`,
		},
		{
			name:      "invalid ipv6 cidr",
			proxies:   []string{"2001:db8::/129"},
			wantError: `rest: invalid trusted proxy "2001:db8::/129"`,
		},
		{
			name:      "missing prefix length",
			proxies:   []string{"10.0.0.0/"},
			wantError: `rest: invalid trusted proxy "10.0.0.0/"`,
		},
		{
			name:      "invalid entry after valid entry",
			proxies:   []string{"10.0.0.1", "bad"},
			wantError: `rest: invalid trusted proxy "bad"`,
		},
		{
			name:      "invalid entry after wildcard",
			proxies:   []string{"*", "bad"},
			wantError: `rest: invalid trusted proxy "bad"`,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := rest.ParseProxies(test.proxies...)
			require.Error(t, err)
			assert.ErrorContains(t, err, test.wantError)
			assert.Equal(t, rest.Proxies{}, got)
		})
	}
}

func TestEngineRejectsInvalidProxies(t *testing.T) {
	tests := []struct {
		name    string
		proxies []string
	}{
		{name: "invalid address", proxies: []string{"not-an-ip"}},
		{name: "invalid cidr", proxies: []string{"10.0.0.0/33"}},
		{name: "valid then invalid", proxies: []string{"10.0.0.1", "bad"}},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			requirePanic(t, func() {
				rest.New(rest.Options{Proxies: test.proxies})
			})
		})
	}
}

func TestClientIP(t *testing.T) {
	tests := []struct {
		name    string
		proxies []string
		remote  string
		headers [][2]string
		want    string
	}{
		{
			name:    "untrusted peer ignores forwarded header",
			remote:  "198.51.100.8:4321",
			headers: [][2]string{{"X-Forwarded-For", "203.0.113.9"}},
			want:    "198.51.100.8",
		},
		{
			name:    "trusted peer cidr",
			proxies: []string{"198.51.100.8/32"},
			remote:  "198.51.100.8:4321",
			headers: [][2]string{{"X-Forwarded-For", "203.0.113.9"}},
			want:    "203.0.113.9",
		},
		{
			name:    "trusted peer plain address",
			proxies: []string{"198.51.100.8"},
			remote:  "198.51.100.8:4321",
			headers: [][2]string{{"X-Forwarded-For", "203.0.113.9"}},
			want:    "203.0.113.9",
		},
		{
			name:    "trusted chain",
			proxies: []string{"198.51.100.8/32", "203.0.113.0/24"},
			remote:  "198.51.100.8:4321",
			headers: [][2]string{{"X-Forwarded-For", "192.0.2.7, 203.0.113.9"}},
			want:    "192.0.2.7",
		},
		{
			name:    "rightmost untrusted wins over spoofed leftmost",
			proxies: []string{"10.0.0.0/8"},
			remote:  "10.0.0.1:4321",
			headers: [][2]string{{"X-Forwarded-For", "203.0.113.9, 192.0.2.7"}},
			want:    "192.0.2.7",
		},
		{
			name:    "all forwarded peers trusted falls back to leftmost",
			proxies: []string{"10.0.0.0/8"},
			remote:  "10.0.0.1:4321",
			headers: [][2]string{{"X-Forwarded-For", "10.0.0.2, 10.0.0.3"}},
			want:    "10.0.0.2",
		},
		{
			name:    "multiple forwarded header lines scanned right to left",
			proxies: []string{"10.0.0.0/8"},
			remote:  "10.0.0.1:4321",
			headers: [][2]string{
				{"X-Forwarded-For", "203.0.113.5"},
				{"X-Forwarded-For", "10.0.0.2, 198.51.100.6"},
			},
			want: "198.51.100.6",
		},
		{
			name:    "trusted peer without forwarded header",
			proxies: []string{"198.51.100.8/32"},
			remote:  "198.51.100.8:4321",
			want:    "198.51.100.8",
		},
		{
			name:    "ipv6 trusted peer and forwarded ipv6",
			proxies: []string{"2001:db8::/32"},
			remote:  "[2001:db8::1]:4321",
			headers: [][2]string{{"X-Forwarded-For", "[2001:db8::2]:1234, [2001:db9::7]:4321"}},
			want:    "2001:db9::7",
		},
		{
			name:    "forwarded host port and whitespace",
			proxies: []string{"10.0.0.0/8"},
			remote:  "10.0.0.1:4321",
			headers: [][2]string{{"X-Forwarded-For", " 192.0.2.7:5678 , 10.0.0.2:9999 "}},
			want:    "192.0.2.7",
		},
		{
			name:    "malformed forwarded entries are skipped",
			proxies: []string{"10.0.0.0/8"},
			remote:  "10.0.0.1:4321",
			headers: [][2]string{{"X-Forwarded-For", "203.0.113.9, not-an-ip, , 10.0.0.2"}},
			want:    "203.0.113.9",
		},
		{
			name:    "all forwarded entries malformed falls back to peer",
			proxies: []string{"10.0.0.0/8"},
			remote:  "10.0.0.1:4321",
			headers: [][2]string{{"X-Forwarded-For", "not-an-ip, , bad:port"}},
			want:    "10.0.0.1",
		},
		{
			name:    "ipv4 mapped trusted peer",
			proxies: []string{"::ffff:192.168.1.10"},
			remote:  "[::ffff:192.168.1.10]:4321",
			headers: [][2]string{{"X-Forwarded-For", "203.0.113.9"}},
			want:    "203.0.113.9",
		},
		{
			name:    "missing peer port",
			proxies: []string{"198.51.100.8"},
			remote:  "198.51.100.8",
			headers: [][2]string{{"X-Forwarded-For", "203.0.113.9"}},
			want:    "203.0.113.9",
		},
		{
			name:    "cidr with host bits",
			proxies: []string{"10.0.0.7/8"},
			remote:  "10.1.2.3:4321",
			headers: [][2]string{{"X-Forwarded-For", "203.0.113.9"}},
			want:    "203.0.113.9",
		},
		{
			name:    "wildcard trusts all peers",
			proxies: []string{" * "},
			remote:  "198.51.100.8:4321",
			headers: [][2]string{{"X-Forwarded-For", "203.0.113.9, 192.0.2.7"}},
			want:    "203.0.113.9",
		},
		{
			name:    "standard forwarded header is ignored",
			proxies: []string{"10.0.0.0/8"},
			remote:  "10.0.0.1:4321",
			headers: [][2]string{{"Forwarded", "for=203.0.113.9"}},
			want:    "10.0.0.1",
		},
		{
			name:    "unknown peer is not trusted by wildcard",
			proxies: []string{"*"},
			remote:  "unknown",
			headers: [][2]string{{"X-Forwarded-For", "203.0.113.9"}},
			want:    "unknown",
		},
		{
			name:    "empty remote address",
			proxies: []string{"*"},
			headers: [][2]string{{"X-Forwarded-For", "203.0.113.9"}},
			want:    "",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			engine := newEngine(testOptions{
				Proxies: test.proxies,
				Routes: func(r *rest.Router) {
					r.Get("/", func(c *rest.Context) error {
						return c.Text(c.Req.ClientIP())
					})
				},
			})
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			req.RemoteAddr = test.remote
			for _, header := range test.headers {
				req.Header.Add(header[0], header[1])
			}

			resp := pass(t, engine, req)
			require.Equal(t, http.StatusOK, resp.Code)
			assert.Equal(t, test.want, resp.Body.String())
		})
	}
}
