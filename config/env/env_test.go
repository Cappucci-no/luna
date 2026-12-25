package env_test

import (
	"errors"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Cappucci-no/luna/config/env"
)

func TestDefaultsAndEmptyValues(t *testing.T) {
	const key = "LUNA_TEST_SETTING"
	tests := []struct {
		name       string
		present    bool
		value      string
		wantString string
		wantPanic  bool
	}{
		{name: "missing", wantString: "x"},
		{name: "explicit empty", present: true, value: "", wantPanic: true},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			unset(t, key)
			if test.present {
				t.Setenv(key, test.value)
				v, ok := os.LookupEnv(key)
				require.True(t, ok)
				assert.Equal(t, test.value, v)
			}

			assert.Equal(t, test.wantString, env.String(key, "x"))
			assert.Empty(t, env.String(key))

			_, err := env.Require(key)
			require.Error(t, err)
			assert.EqualError(t, err, "env: "+key+" is required")
			if test.wantPanic {
				want := "env: invalid value for " + key
				assert.PanicsWithError(t, want, func() { env.Bool(key) })
				assert.PanicsWithError(t, want, func() { env.Int(key, 42) })
				assert.PanicsWithError(t, want, func() { env.Int64(key) })
				assert.PanicsWithError(t, want, func() { env.Duration(key, time.Minute) })
				return
			}
			assert.False(t, env.Bool(key))
			assert.Equal(t, 42, env.Int(key, 42))
			assert.Zero(t, env.Int64(key))
			assert.Equal(t, time.Minute, env.Duration(key, time.Minute))
		})
	}
}

func TestTypedValues(t *testing.T) {
	tests := []struct {
		name  string
		key   string
		value string
		read  func(string) any
		want  any
	}{
		{name: "int", key: "LUNA_TEST_INT", value: "42", read: func(k string) any { return env.Int(k) }, want: 42},
		{name: "int zero", key: "LUNA_TEST_INT", value: "0", read: func(k string) any { return env.Int(k) }, want: 0},
		{name: "int negative", key: "LUNA_TEST_INT", value: "-7", read: func(k string) any { return env.Int(k) }, want: -7},
		{name: "int64", key: "LUNA_TEST_INT64", value: "4294967296", read: func(k string) any { return env.Int64(k) }, want: int64(1 << 32)},
		{name: "int64 negative", key: "LUNA_TEST_INT64", value: "-4294967296", read: func(k string) any { return env.Int64(k) }, want: int64(-(1 << 32))},
		{name: "duration whole seconds", key: "LUNA_TEST_DURATION", value: "42", read: func(k string) any { return env.Duration(k) }, want: 42 * time.Second},
		{name: "duration fractional", key: "LUNA_TEST_DURATION", value: "1.5s", read: func(k string) any { return env.Duration(k) }, want: 1500 * time.Millisecond},
		{name: "duration negative seconds", key: "LUNA_TEST_DURATION", value: "-3", read: func(k string) any { return env.Duration(k) }, want: -3 * time.Second},
		{name: "bool uppercase true", key: "LUNA_TEST_BOOL", value: "TRUE", read: func(k string) any { return env.Bool(k) }, want: true},
		{name: "bool yes", key: "LUNA_TEST_BOOL", value: "yes", read: func(k string) any { return env.Bool(k) }, want: true},
		{name: "bool on", key: "LUNA_TEST_BOOL", value: "ON", read: func(k string) any { return env.Bool(k) }, want: true},
		{name: "bool zero", key: "LUNA_TEST_BOOL", value: "0", read: func(k string) any { return env.Bool(k) }, want: false},
		{name: "bool no", key: "LUNA_TEST_BOOL", value: "no", read: func(k string) any { return env.Bool(k) }, want: false},
		{name: "bool parenthesized false", key: "LUNA_TEST_BOOL", value: "(false)", read: func(k string) any { return env.Bool(k) }, want: false},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Setenv(test.key, test.value)
			assert.Equal(t, test.want, test.read(test.key))
		})
	}

	const key = "LUNA_TEST_SETTING"
	t.Setenv(key, " a, , b, ")
	assert.Equal(t, []string{"a", "b"}, env.List(key))

	got, err := env.Require(key)
	require.NoError(t, err)
	assert.Equal(t, " a, , b, ", got)
}

func TestParseBool(t *testing.T) {
	tests := []struct {
		name    string
		value   string
		want    bool
		wantErr bool
	}{
		{name: "true", value: "true", want: true},
		{name: "uppercase true", value: "TRUE", want: true},
		{name: "title true", value: "True", want: true},
		{name: "t", value: "t", want: true},
		{name: "one", value: "1", want: true},
		{name: "on", value: "on", want: true},
		{name: "yes", value: "yes", want: true},
		{name: "parenthesized true", value: "(true)", want: true},
		{name: "false", value: "false", want: false},
		{name: "uppercase false", value: "FALSE", want: false},
		{name: "f", value: "f", want: false},
		{name: "zero", value: "0", want: false},
		{name: "off", value: "off", want: false},
		{name: "no", value: "no", want: false},
		{name: "parenthesized false", value: "(false)", want: false},
		{name: "empty", value: "", wantErr: true},
		{name: "unknown", value: "maybe", wantErr: true},
		{name: "surrounding spaces", value: " true ", wantErr: true},
		{name: "numeric two", value: "2", wantErr: true},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := env.ParseBool(test.value)
			if test.wantErr {
				require.EqualError(t, err, "env: invalid boolean")
				assert.False(t, got)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, test.want, got)
		})
	}
}

func TestParseDuration(t *testing.T) {
	tests := []struct {
		name    string
		value   string
		want    time.Duration
		wantErr bool
	}{
		{name: "whole seconds", value: "30", want: 30 * time.Second},
		{name: "zero seconds", value: "0", want: 0},
		{name: "negative seconds", value: "-3", want: -3 * time.Second},
		{name: "go duration", value: "1.5s", want: 1500 * time.Millisecond},
		{name: "minutes", value: "2m", want: 2 * time.Minute},
		{name: "overflow seconds", value: "9223372036854775807", wantErr: true},
		{name: "empty", value: "", wantErr: true},
		{name: "invalid unit", value: "1x", wantErr: true},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := env.ParseDuration(test.value)
			if test.wantErr {
				require.Error(t, err)
				assert.Zero(t, got)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, test.want, got)
		})
	}
}

func TestInvalidValues(t *testing.T) {
	const key = "LUNA_TEST_SETTING"
	t.Setenv(key, "secret")

	n, err := env.Value(key, 80, strconv.Atoi)
	require.Error(t, err)
	assert.Equal(t, 80, n)
	assert.EqualError(t, err, "env: invalid value for "+key)
	assert.NotContains(t, err.Error(), "secret")

	tests := []struct {
		name string
		read func()
	}{
		{name: "int", read: func() { env.Int(key, 80) }},
		{name: "int64", read: func() { env.Int64(key) }},
		{name: "bool", read: func() { env.Bool(key) }},
		{name: "duration", read: func() { env.Duration(key) }},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			assert.PanicsWithError(t, "env: invalid value for "+key, test.read)
		})
	}
}

func TestValue(t *testing.T) {
	const key = "LUNA_TEST_VALUE"
	tests := []struct {
		name     string
		present  bool
		value    string
		fallback int
		decode   func(string) (int, error)
		want     int
		wantErr  string
		wantCall bool
	}{
		{
			name:     "missing does not decode",
			fallback: 7,
			want:     7,
			decode: func(string) (int, error) {
				return 0, errors.New("should not run")
			},
		},
		{
			name:     "present decodes raw text",
			present:  true,
			value:    " 42 ",
			fallback: 7,
			decode: func(raw string) (int, error) {
				return strconv.Atoi(strings.TrimSpace(raw))
			},
			want:     42,
			wantCall: true,
		},
		{
			name:     "decode error hides decoder details",
			present:  true,
			value:    "secret",
			fallback: 7,
			decode: func(string) (int, error) {
				return 0, errors.New("secret decoder detail")
			},
			want:     7,
			wantErr:  "env: invalid value for " + key,
			wantCall: true,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			unset(t, key)
			if test.present {
				t.Setenv(key, test.value)
			}
			called := false
			decode := func(raw string) (int, error) {
				called = true
				return test.decode(raw)
			}

			got, err := env.Value(key, test.fallback, decode)
			assert.Equal(t, test.wantCall, called)
			assert.Equal(t, test.want, got)
			if test.wantErr != "" {
				require.EqualError(t, err, test.wantErr)
				assert.NotContains(t, err.Error(), "secret")
				return
			}
			require.NoError(t, err)
		})
	}
}

func TestList(t *testing.T) {
	const key = "LUNA_TEST_LIST"
	tests := []struct {
		name    string
		present bool
		value   string
		want    []string
	}{
		{name: "missing", want: nil},
		{name: "empty", present: true, value: "", want: nil},
		{name: "only separators", present: true, value: " , , ", want: nil},
		{name: "single", present: true, value: "a", want: []string{"a"}},
		{name: "trims and skips blanks", present: true, value: " a, , b, ", want: []string{"a", "b"}},
		{name: "preserves order and duplicates", present: true, value: "a,b,a", want: []string{"a", "b", "a"}},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			unset(t, key)
			if test.present {
				t.Setenv(key, test.value)
			}
			assert.Equal(t, test.want, env.List(key))
		})
	}
}

func TestRequire(t *testing.T) {
	const key = "LUNA_TEST_REQUIRED"
	unset(t, key)
	_, err := env.Require(key)
	require.EqualError(t, err, "env: "+key+" is required")

	t.Setenv(key, "")
	_, err = env.Require(key)
	require.EqualError(t, err, "env: "+key+" is required")

	t.Setenv(key, " secret ")
	got, err := env.Require(key)
	require.NoError(t, err)
	assert.Equal(t, " secret ", got)
}

func TestMultipleDefaultsPanic(t *testing.T) {
	const key = "LUNA_TEST_DEFAULTS"
	tests := []struct {
		name string
		read func()
	}{
		{name: "string", read: func() { env.String(key, "a", "b") }},
		{name: "int", read: func() { env.Int(key, 1, 2) }},
		{name: "int64", read: func() { env.Int64(key, 1, 2) }},
		{name: "bool", read: func() { env.Bool(key, false, true) }},
		{name: "duration", read: func() { env.Duration(key, time.Second, time.Minute) }},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			assert.PanicsWithValue(t, "env: expected at most one default value", test.read)
		})
	}
}

func TestDurationRejectsOverflow(t *testing.T) {
	t.Setenv("LUNA_TEST_SECONDS", "9223372036854775807")
	assert.PanicsWithError(t, "env: invalid value for LUNA_TEST_SECONDS", func() {
		env.Duration("LUNA_TEST_SECONDS")
	})
}

func unset(t *testing.T, key string) {
	t.Helper()
	t.Setenv(key, "")
	require.NoError(t, os.Unsetenv(key))
}
