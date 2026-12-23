package env_test

import (
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Cappucci-no/luna/config/env"
)

func unset(t *testing.T, key string) {
	t.Helper()
	t.Setenv(key, "")
	if err := os.Unsetenv(key); err != nil {
		t.Fatal(err)
	}
}

func TestDefaultsAndEmptyValues(t *testing.T) {
	const key = "LUNA_TEST_SETTING"
	unset(t, key)
	if env.String(key, "x") != "x" || env.Bool(key) || env.Int(key, 42) != 42 || env.Int64(key) != 0 || env.Duration(key, time.Minute) != time.Minute {
		t.Fatal("missing key did not use defaults")
	}
	if _, err := env.Require(key); err == nil {
		t.Fatal("missing required key accepted")
	}
	t.Setenv(key, "")
	if v, ok := os.LookupEnv(key); !ok || v != "" || env.String(key, "x") != "" {
		t.Fatal("explicit empty value lost")
	}
	if _, err := env.Require(key); err == nil {
		t.Fatal("empty required key accepted")
	}
}

func TestTypedValues(t *testing.T) {
	const key = "LUNA_TEST_SETTING"
	t.Setenv(key, "42")
	if env.Int(key) != 42 || env.Duration(key) != 42*time.Second {
		t.Fatal("whole number")
	}
	t.Setenv(key, "4294967296")
	if env.Int64(key) != 1<<32 {
		t.Fatal("int64")
	}
	t.Setenv(key, "1.5s")
	if env.Duration(key) != 1500*time.Millisecond {
		t.Fatal("duration")
	}
	for s, want := range map[string]bool{"TRUE": true, "yes": true, "ON": true, "0": false, "no": false, "(false)": false} {
		t.Setenv(key, s)
		if env.Bool(key) != want {
			t.Fatal(s)
		}
	}
	t.Setenv(key, " a, , b, ")
	if !slices.Equal(env.List(key), []string{"a", "b"}) {
		t.Fatal("list")
	}
	if got, err := env.Require(key); err != nil || got != " a, , b, " {
		t.Fatal(got, err)
	}
}

func TestInvalidValues(t *testing.T) {
	const key = "LUNA_TEST_SETTING"
	t.Setenv(key, "secret")
	if n, err := env.Value(key, 80, strconv.Atoi); n != 80 || err == nil || !strings.Contains(err.Error(), key) || strings.Contains(err.Error(), "secret") {
		t.Fatal(n, err)
	}
	for _, read := range []func(){
		func() { env.Int(key, 80) },
		func() { env.Bool(key) },
		func() { env.Duration(key) },
		func() { env.Int64(key) },
	} {
		func() {
			defer func() {
				got := fmt.Sprint(recover())
				if !strings.Contains(got, key) || strings.Contains(got, "secret") {
					t.Fatal(got)
				}
			}()
			read()
		}()
	}
}

func TestDurationRejectsOverflow(t *testing.T) {
	t.Setenv("LUNA_TEST_SECONDS", "9223372036854775807")
	defer func() {
		if got := fmt.Sprint(recover()); !strings.Contains(got, "LUNA_TEST_SECONDS") {
			t.Fatalf("unexpected panic: %s", got)
		}
	}()
	env.Duration("LUNA_TEST_SECONDS")
}
