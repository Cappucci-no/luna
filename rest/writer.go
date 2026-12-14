package rest

import (
	"bufio"
	"io"
	"net"
	"net/http"
)

// responseWriter tracks response state without buffering the body.
type responseWriter struct {
	raw http.ResponseWriter

	status        int
	pendingStatus int
	writeErr      error // First I/O failure for net/http helpers that return no error.
	committed     bool
}

var _ http.ResponseWriter = (*responseWriter)(nil)

// Header returns the underlying header map.
func (w *responseWriter) Header() http.Header {
	return w.raw.Header()
}

// WriteHeader commits immediately. Informational statuses other than 101 do not
// commit the final response. A producer that supplies a default success code
// keeps the final status selected through pendingStatus.
func (w *responseWriter) WriteHeader(status int) {
	if w.committed {
		return
	}

	// A producer may supply a default success code. Preserve Range, redirects
	// and errors selected by net/http.
	if status == http.StatusOK && w.pendingStatus != 0 {
		status = w.pendingStatus
	}

	w.raw.WriteHeader(status)

	if status >= 100 && status < 200 && status != http.StatusSwitchingProtocols {
		return
	}

	w.status, w.committed = status, true
	w.pendingStatus = 0
}

// Write commits status 200 if needed, then writes the body.
func (w *responseWriter) Write(data []byte) (int, error) {
	w.WriteHeader(http.StatusOK)

	n, err := w.raw.Write(data)
	w.record(err)

	return n, err
}

// WriteString commits status 200 if needed, then writes the string.
func (w *responseWriter) WriteString(value string) (int, error) {
	w.WriteHeader(http.StatusOK)

	n, err := io.WriteString(w.raw, value)
	w.record(err)

	return n, err
}

// ReadFrom preserves the underlying writer's io.Copy optimizations.
func (w *responseWriter) ReadFrom(reader io.Reader) (int64, error) {
	w.WriteHeader(http.StatusOK)

	n, err := io.Copy(w.raw, reader)
	w.record(err)

	return n, err
}

// Committed also becomes true after successful connection hijacking.
func (w *responseWriter) Committed() bool {
	return w.committed
}

// Unwrap exposes underlying capabilities to http.ResponseController.
func (w *responseWriter) Unwrap() http.ResponseWriter {
	return w.raw
}

// FlushError commits status 200 if needed. A failed flush does not undo it.
func (w *responseWriter) FlushError() error {
	w.WriteHeader(http.StatusOK)

	err := http.NewResponseController(w.raw).Flush()
	w.record(err)

	return err
}

// Hijack detaches the connection from net/http.
func (w *responseWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	conn, rw, err := http.NewResponseController(w.raw).Hijack()
	if err == nil {
		w.committed = true
	}

	return conn, rw, err
}

// record keeps the first I/O failure.
func (w *responseWriter) record(err error) {
	if err != nil && w.writeErr == nil {
		w.writeErr = err
	}
}
