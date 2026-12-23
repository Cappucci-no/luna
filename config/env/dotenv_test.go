package env_test

import (
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/Cappucci-no/luna/config/env"
)

func TestLoad(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("LUNA_TEST_HOST", "process")
	t.Setenv("LUNA_TEST_EMPTY", "")
	for _, key := range []string{"LUNA_TEST_URL", "LUNA_TEST_PORT", "LUNA_TEST_LITERAL"} {
		unset(t, key)
	}
	const file = `LUNA_TEST_HOST=file
LUNA_TEST_EMPTY=ignored
export LUNA_TEST_PORT=9000 # port
LUNA_TEST_URL="https://${LUNA_TEST_HOST}:$LUNA_TEST_PORT"
LUNA_TEST_LITERAL='$LUNA_TEST_HOST'
`
	if err := os.WriteFile(".env", []byte(file), 0600); err != nil {
		t.Fatal(err)
	}
	if err := env.Load(".env"); err != nil {
		t.Fatal(err)
	}
	if os.Getenv("LUNA_TEST_HOST") != "process" || env.String("LUNA_TEST_EMPTY", "default") != "" || env.String("LUNA_TEST_URL") != "https://process:9000" || env.String("LUNA_TEST_LITERAL") != "$LUNA_TEST_HOST" {
		t.Fatal("unexpected precedence or expansion")
	}
}

func TestLoadErrors(t *testing.T) {
	t.Chdir(t.TempDir())
	unset(t, "LUNA_TEST_FIRST")
	if err := env.Load(".env"); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	if err := os.WriteFile(".env", []byte("LUNA_TEST_FIRST=1\nBROKEN=\"unterminated"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := env.Load(".env"); err == nil || !strings.Contains(err.Error(), ".env: line 2") {
		t.Fatal(err)
	}
	if _, ok := os.LookupEnv("LUNA_TEST_FIRST"); ok {
		t.Fatal("partially applied invalid file")
	}
}

func TestReadFileExpansion(t *testing.T) {
	t.Chdir(t.TempDir())
	unset(t, "LUNA_TEST_COLOR")
	unset(t, "LUNA_TEST_MESSAGE")
	t.Setenv("LUNA_TEST_EMPTY", "")
	const file = `LUNA_TEST_COLOR=blue
LUNA_TEST_MESSAGE="${LUNA_TEST_COLOR}|${LUNA_TEST_EMPTY-default}|${LUNA_TEST_EMPTY:-default}|\$HOME"
`
	if err := os.WriteFile(".env", []byte(file), 0600); err != nil {
		t.Fatal(err)
	}
	values, err := env.ReadFile(".env")
	if err != nil {
		t.Fatal(err)
	}
	if got := values["LUNA_TEST_MESSAGE"]; got != "blue||default|$HOME" {
		t.Fatalf("message = %q", got)
	}
	if _, ok := os.LookupEnv("LUNA_TEST_COLOR"); ok {
		t.Fatal("ReadFile modified the environment")
	}
}

func TestLoadRejectsInvalidInputBeforeExport(t *testing.T) {
	t.Chdir(t.TempDir())
	unset(t, "LUNA_TEST_FIRST")
	for _, invalid := range []string{"BAD=bad\x00value", "1BAD=value", "BAD!=value"} {
		if err := os.WriteFile(".env", []byte("LUNA_TEST_FIRST=ok\n"+invalid), 0600); err != nil {
			t.Fatal(err)
		}
		if err := env.Load(".env"); err == nil {
			t.Fatalf("accepted %q", invalid)
		}
		if _, ok := os.LookupEnv("LUNA_TEST_FIRST"); ok {
			t.Fatal("partially exported invalid input")
		}
	}
}
