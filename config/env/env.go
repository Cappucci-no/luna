// Package env reads process settings at startup.
// Missing keys use the optional fallback or the type's zero value.
// Typed helpers panic on invalid settings; use Value or Require to return an error.
package env

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

// Require returns an environment value, or an error when it is missing or empty.
//
//	dsn, err := env.Require("DATABASE_URL")
func Require(key string) (string, error) {
	if value := os.Getenv(key); value != "" {
		return value, nil
	}
	return "", fmt.Errorf("env: %s is required", key)
}

// String returns the environment value or the optional default.
// Explicitly empty values are preserved.
//
//	name := env.String("APP_NAME", "Luna")
func String(key string, defaults ...string) string {
	fallback := defaultValue(defaults)
	if v, ok := os.LookupEnv(key); ok {
		return v
	}

	return fallback
}

// Int reads a decimal integer.
//
//	port := env.Int("SERVER_PORT", 8080)
func Int(key string, defaults ...int) int {
	return mustValue(key, defaults, strconv.Atoi)
}

// Int64 reads a signed decimal integer.
//
//	limit := env.Int64("REST_MAX_BODY_BYTES", 8<<20)
func Int64(key string, defaults ...int64) int64 {
	return mustValue(key, defaults, func(s string) (int64, error) {
		return strconv.ParseInt(s, 10, 64)
	})
}

// Bool reads a boolean, including yes/no and on/off.
//
//	debug := env.Bool("APP_DEBUG")
func Bool(key string, defaults ...bool) bool {
	return mustValue(key, defaults, ParseBool)
}

// Duration reads a Go duration or whole seconds.
//
//	timeout := env.Duration("TIMEOUT", time.Minute)
func Duration(key string, defaults ...time.Duration) time.Duration {
	return mustValue(key, defaults, ParseDuration)
}

// ParseBool decodes the same boolean spellings as Bool without reading a key.
//
//	debug, err := env.ParseBool("yes")
func ParseBool(value string) (bool, error) {
	switch strings.ToLower(value) {
	case "true", "t", "1", "on", "yes", "(true)":
		return true, nil
	case "false", "f", "0", "off", "no", "(false)":
		return false, nil
	}

	return false, errors.New("env: invalid boolean")
}

// ParseDuration accepts Go durations and whole seconds.
//
//	timeout, err := env.ParseDuration("30")
func ParseDuration(value string) (time.Duration, error) {
	if _, err := strconv.ParseInt(value, 10, 64); err == nil {
		value += "s"
	}

	return time.ParseDuration(value)
}

// List splits comma-separated items, trimming whitespace and skipping blanks.
//
//	hosts := env.List("ALLOWED_HOSTS")
func List(key string) []string {
	var items []string
	for item := range strings.SplitSeq(os.Getenv(key), ",") {
		if item = strings.TrimSpace(item); item != "" {
			items = append(items, item)
		}
	}

	return items
}

// Value applies decode to a present value.
// Errors identify the key only, since decoder messages may contain secrets.
//
//	port, err := env.Value("PORT", 8080, strconv.Atoi)
func Value[T any](key string, fallback T, decode func(string) (T, error)) (T, error) {
	raw, ok := os.LookupEnv(key)
	if !ok {
		return fallback, nil
	}
	value, err := decode(raw)
	if err != nil {
		return fallback, fmt.Errorf("env: invalid value for %s", key)
	}

	return value, nil
}

// mustValue panics when Value fails.
func mustValue[T any](key string, defaults []T, decode func(string) (T, error)) T {
	value, err := Value(key, defaultValue(defaults), decode)
	if err != nil {
		panic(err)
	}

	return value
}

// defaultValue panics when more than one default is provided.
func defaultValue[T any](values []T) T {
	switch len(values) {
	case 0:
		var zero T
		return zero
	case 1:
		return values[0]
	default:
		panic("env: expected at most one default value")
	}
}
