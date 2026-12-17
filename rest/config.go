package rest

import (
	"fmt"
	"io/fs"
	"time"
)

const NoLimit int64 = -1

type Config struct {
	Timeout time.Duration

	BodyTimeout time.Duration

	Limits Limits

	MultipartMemory int64

	DisallowUnknownJSONFields bool

	AccessLog AccessLog
}

type Limits struct {
	Body int64

	Uploads int64

	Fields int

	Files int
}

func (l Limits) merge(o Limits) Limits {
	if o.Body != 0 {
		l.Body = o.Body
	}
	if o.Uploads != 0 {
		l.Uploads = o.Uploads
	}
	if o.Fields != 0 {
		l.Fields = o.Fields
	}
	if o.Files != 0 {
		l.Files = o.Files
	}

	return l
}

func (c Config) validate() error {
	if c.Timeout < 0 || c.BodyTimeout < 0 {
		return fmt.Errorf("rest: timeouts must not be negative")
	}
	if c.Limits.Body < NoLimit {
		return ErrInvalidBodyLimit
	}
	if c.Limits.Uploads < NoLimit {
		return fmt.Errorf("rest: upload limit must not be below rest.NoLimit")
	}
	if c.Limits.Fields < int(NoLimit) || c.Limits.Files < int(NoLimit) {
		return fmt.Errorf("rest: form limits must not be below rest.NoLimit")
	}

	return nil
}

type AccessLog struct {
	Enabled bool

	SkipPaths []string
}

type IPResolver func(remoteAddr string) string

type Options struct {
	Config     func(*Config)
	Routes     func(*Router)
	Middleware func(*Chain)

	Errors func(*Errors)

	IPResolver IPResolver

	Files fs.FS

	Renderer Renderer
}

func DefaultConfig() Config {
	return Config{
		BodyTimeout: 60 * time.Second,
		Limits: Limits{
			Body:    8 << 20,
			Uploads: 64 << 20,
			Fields:  1000,
			Files:   20,
		},
		MultipartMemory:           4 << 20,
		DisallowUnknownJSONFields: true,
	}
}
