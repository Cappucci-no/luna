package rest

import (
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"path"
	"strings"
	"sync"

	"github.com/Cappucci-no/luna/validation"
)

// detectHeadBytes is how many leading bytes are inspected for the media type.
const detectHeadBytes = 512

// Upload is a file received in a multipart request. It implements
// validation.File, so file rules such as rule.File, rule.Image, rule.Mimes, and
// rule.Extensions accept an *Upload field directly.
//
// The underlying temporary file belongs to the request and is removed when the
// handler returns. Copy or store the contents before returning, and never use
// Name as a filesystem path.
type Upload struct {
	header *multipart.FileHeader

	once        sync.Once
	contentType string
	extension   string
}

var _ validation.File = (*Upload)(nil)

// NewUpload wraps a multipart file header as an Upload.
func NewUpload(header *multipart.FileHeader) *Upload {
	return &Upload{header: header}
}

// Name returns the base filename supplied by the client.
func (u *Upload) Name() string {
	return path.Base(u.header.Filename)
}

// Size returns the file size in bytes.
func (u *Upload) Size() int64 {
	return u.header.Size
}

// Open opens the uploaded file for reading. The caller must close it.
func (u *Upload) Open() (multipart.File, error) {
	return u.header.Open()
}

// ContentType detects the MIME type by inspecting the file bytes, ignoring the
// client-supplied Content-Type header.
func (u *Upload) ContentType() string {
	u.detect()

	return u.contentType
}

// Extension returns the extension matching the detected file type, without a
// leading dot, falling back to the client filename's extension.
func (u *Upload) Extension() string {
	u.detect()

	return u.extension
}

// detect fills contentType and extension once from the file bytes.
func (u *Upload) detect() {
	u.once.Do(func() {
		u.contentType = "application/octet-stream"

		if ext := strings.TrimPrefix(path.Ext(u.header.Filename), "."); ext != "" {
			u.extension = strings.ToLower(ext)
		}

		file, err := u.header.Open()
		if err != nil {
			return
		}
		defer file.Close()

		head := make([]byte, detectHeadBytes)
		n, _ := io.ReadFull(file, head)

		media := http.DetectContentType(head[:n])
		if semi := strings.IndexByte(media, ';'); semi >= 0 {
			media = media[:semi]
		}

		u.contentType = media

		if exts, err := mime.ExtensionsByType(media); err == nil && len(exts) > 0 {
			u.extension = strings.TrimPrefix(exts[0], ".")
		}
	})
}
