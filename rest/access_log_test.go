package rest_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/Cappucci-no/luna/rest"
)

// accessRecord is the shape the request pipeline writes through slog.
type accessRecord struct {
	Level      string  `json:"level"`
	Message    string  `json:"msg"`
	Method     string  `json:"method"`
	Path       string  `json:"path"`
	Route      string  `json:"route"`
	Status     int     `json:"status"`
	DurationMS float64 `json:"duration_ms"`
}

// accessLines decodes the records captured by captureLogs.
func accessLines(t *testing.T, buffer *bytes.Buffer) []accessRecord {
	t.Helper()

	var records []accessRecord
	for _, line := range strings.Split(strings.TrimSpace(buffer.String()), "\n") {
		if line == "" {
			continue
		}

		var record accessRecord
		if err := json.Unmarshal([]byte(line), &record); err != nil {
			t.Fatalf("decode %q: %v", line, err)
		}
		if record.Message != "request completed" {
			continue
		}
		records = append(records, record)
	}

	return records
}

func TestAccessLogRecordsCompletedRequest(t *testing.T) {
	var out bytes.Buffer
	captureLogs(t, &out)

	mux := newMux(rest.Options{Config: func(c *rest.Config) {
		c.AccessLog.Enabled = true
	}})
	mux.Get("/users/{id}", func(c *rest.Context) error { return c.Text("ok") })

	response := serve(serveStandard(t, mux), "GET", "/users/42", "", "")
	if response.Code != 200 {
		t.Fatalf("status = %d, want 200", response.Code)
	}

	records := accessLines(t, &out)
	if len(records) != 1 {
		t.Fatalf("records = %d, want 1: %+v", len(records), records)
	}

	record := records[0]
	if record.Message != "request completed" {
		t.Fatalf("message = %q", record.Message)
	}
	if record.Level != "INFO" {
		t.Fatalf("level = %q, want INFO", record.Level)
	}
	if record.Method != "GET" || record.Path != "/users/42" || record.Route != "/users/{id}" {
		t.Fatalf("request = %+v", record)
	}
	if record.Status != 200 {
		t.Fatalf("status = %d, want 200", record.Status)
	}
	if record.DurationMS < 0 {
		t.Fatalf("duration = %v, want non-negative", record.DurationMS)
	}
}

func TestAccessLogLevelFollowsStatus(t *testing.T) {
	var out bytes.Buffer
	captureLogs(t, &out)

	mux := newMux(rest.Options{Config: func(c *rest.Config) {
		c.AccessLog.Enabled = true
	}})
	mux.Get("/warn", func(c *rest.Context) error { return c.Status(404).JSON(map[string]string{"error": "missing"}) })
	mux.Get("/error", func(c *rest.Context) error { return errors.New("kaput") })

	engine := serveStandard(t, mux)
	serve(engine, "GET", "/warn", "", "")
	serve(engine, "GET", "/error", "", "")

	records := accessLines(t, &out)
	if len(records) != 2 {
		t.Fatalf("records = %d, want 2: %+v", len(records), records)
	}
	if records[0].Level != "WARN" || records[0].Status != 404 {
		t.Fatalf("client error record = %+v", records[0])
	}
	if records[1].Level != "ERROR" || records[1].Status != 500 {
		t.Fatalf("server error record = %+v", records[1])
	}
}

func TestAccessLogSkipsConfiguredPaths(t *testing.T) {
	var out bytes.Buffer
	captureLogs(t, &out)

	mux := newMux(rest.Options{Config: func(c *rest.Config) {
		c.AccessLog.Enabled = true
		c.AccessLog.SkipPaths = []string{"/health"}
	}})
	mux.Get("/health", func(c *rest.Context) error { return c.Text("ok") })
	mux.Get("/greeting", func(c *rest.Context) error { return c.Text("hi") })

	engine := serveStandard(t, mux)
	serve(engine, "GET", "/health", "", "")
	if records := accessLines(t, &out); len(records) != 0 {
		t.Fatalf("skipped path recorded: %+v", records)
	}

	serve(engine, "GET", "/greeting", "", "")
	records := accessLines(t, &out)
	if len(records) != 1 || records[0].Path != "/greeting" {
		t.Fatalf("records = %+v", records)
	}
}

func TestAccessLogIsOffByDefault(t *testing.T) {
	var out bytes.Buffer
	captureLogs(t, &out)

	mux := newMux()
	mux.Get("/greeting", func(c *rest.Context) error { return c.Text("hi") })

	serve(serveStandard(t, mux), "GET", "/greeting", "", "")
	if records := accessLines(t, &out); len(records) != 0 {
		t.Fatalf("records written while disabled: %+v", records)
	}
}

func TestContextRouteReportsPattern(t *testing.T) {
	mux := newMux()
	mux.Get("/users/{id}", func(c *rest.Context) error { return c.Text(c.Route()) })

	response := serve(serveStandard(t, mux), "GET", "/users/7", "", "")
	if body := response.Body.String(); body != "/users/{id}" {
		t.Fatalf("route = %q, want the pattern", body)
	}
}
