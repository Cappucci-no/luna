package rest

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type fastWriter struct {
	*httptest.ResponseRecorder
	strings, reads int
	err            error
}

func (w *fastWriter) Write(v []byte) (int, error) {
	n, _ := w.ResponseRecorder.Write(v[:3])

	return n, w.err
}

func (w *fastWriter) WriteString(v string) (int, error) {
	w.strings++
	n, _ := w.ResponseRecorder.WriteString(v[:3])

	return n, w.err
}

func (w *fastWriter) ReadFrom(reader io.Reader) (int64, error) {
	w.reads++
	n, _ := io.Copy(w.ResponseRecorder, io.LimitReader(reader, 3))

	return n, w.err
}

func (w *fastWriter) FlushError() error { return w.err }

func TestWriterFastPathsPreservePartialWrites(t *testing.T) {
	for _, test := range []struct {
		name string
		read bool
	}{
		{"string", false},
		{"reader", true},
	} {
		t.Run(test.name, func(t *testing.T) {
			want := errors.New("connection closed")
			raw := &fastWriter{ResponseRecorder: httptest.NewRecorder(), err: want}
			writer := &responseWriter{raw: raw}

			var n int64
			var err error
			if test.read {
				// Hide strings.Reader.WriteTo so io.Copy selects ReaderFrom.
				n, err = io.Copy(writer, io.LimitReader(strings.NewReader("abcdef"), 6))
			} else {
				var count int
				count, err = io.WriteString(writer, "abcdef")
				n = int64(count)
			}

			if n != 3 || err != want || !writer.Committed() || writer.status != 200 {
				t.Fatalf("n=%d err=%v committed=%v status=%d", n, err, writer.Committed(), writer.status)
			}

			if raw.strings+raw.reads != 1 || raw.Body.String() != "abc" {
				t.Fatalf("fast path calls: string=%d reader=%d body=%q", raw.strings, raw.reads, raw.Body.String())
			}
		})
	}
}

func TestResponseMethodsPreservePartialWriteErrors(t *testing.T) {
	for _, test := range []struct {
		name string
		send Handler
	}{
		{"blob", func(c *Context) error { return c.Blob([]byte("abcdef"), "text/plain") }},
		{"text", func(c *Context) error { return c.Text("abcdef") }},
		{"stream ReaderFrom", func(c *Context) error {
			return c.Stream(io.LimitReader(strings.NewReader("abcdef"), 6), "text/plain")
		}},
		{"stream WriterTo", func(c *Context) error {
			return c.Stream(strings.NewReader("abcdef"), "text/plain")
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			want := errors.New("connection closed")
			raw := &fastWriter{ResponseRecorder: httptest.NewRecorder(), err: want}
			app := New(testOptions())

			calls := 0
			app.SetErrorHandler(func(c *Context, err error) {
				calls++
				if err != want || !c.Committed() || c.Response.writer.status != 200 {
					t.Fatalf("err=%v committed=%v status=%d", err, c.Committed(), c.Response.writer.status)
				}
			})
			app.Get("/", test.send)
			app.ServeHTTP(raw, httptest.NewRequest("GET", "/", nil))

			if calls != 1 || raw.Body.String() != "abc" {
				t.Fatalf("error handler calls=%d body=%q", calls, raw.Body.String())
			}
		})
	}
}

type headerWriter struct {
	header http.Header
	codes  []int
}

func (w *headerWriter) Header() http.Header         { return w.header }
func (w *headerWriter) WriteHeader(code int)        { w.codes = append(w.codes, code) }
func (w *headerWriter) Write(p []byte) (int, error) { return len(p), nil }

func TestWriterInformationalAndImplicitCommit(t *testing.T) {
	raw := &headerWriter{header: make(http.Header)}
	writer := &responseWriter{raw: raw}

	writer.WriteHeader(http.StatusEarlyHints)
	if writer.Committed() || writer.status != 0 {
		t.Fatal("informational response committed the final status")
	}

	if _, err := writer.Write([]byte("hello")); err != nil {
		t.Fatal(err)
	}

	writer.WriteHeader(500)
	if writer.status != 200 || len(raw.codes) != 2 || raw.codes[1] != 200 {
		t.Fatalf("writer state: %d %v", writer.status, raw.codes)
	}

	if err := writer.FlushError(); !errors.Is(err, http.ErrNotSupported) {
		t.Fatalf("unsupported flush: %v", err)
	}

	if _, _, err := writer.Hijack(); !errors.Is(err, http.ErrNotSupported) {
		t.Fatalf("unsupported hijack: %v", err)
	}
}
