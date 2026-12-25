package env_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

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
	require.NoError(t, os.WriteFile(".env", []byte(file), 0600))
	require.NoError(t, env.Load(".env"))

	assert.Equal(t, "process", env.String("LUNA_TEST_HOST"))
	assert.Empty(t, env.String("LUNA_TEST_EMPTY", "default"))
	assert.Equal(t, "https://process:9000", env.String("LUNA_TEST_URL"))
	assert.Equal(t, "$LUNA_TEST_HOST", env.String("LUNA_TEST_LITERAL"))
	assert.Equal(t, "9000", env.String("LUNA_TEST_PORT"))
}

func TestLoadErrors(t *testing.T) {
	tests := []struct {
		name      string
		write     bool
		content   string
		wantErrIs error
		wantErr   string
		absentKey string
	}{
		{name: "missing file", wantErrIs: os.ErrNotExist},
		{
			name:      "invalid file",
			write:     true,
			content:   "LUNA_TEST_FIRST=1\nBROKEN=\"unterminated",
			wantErr:   ".env: line 2",
			absentKey: "LUNA_TEST_FIRST",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			if test.absentKey != "" {
				unset(t, test.absentKey)
			}
			if test.write {
				require.NoError(t, os.WriteFile(".env", []byte(test.content), 0600))
			}

			err := env.Load(".env")
			require.Error(t, err)
			if test.wantErrIs != nil {
				assert.ErrorIs(t, err, test.wantErrIs)
			}
			if test.wantErr != "" {
				assert.ErrorContains(t, err, test.wantErr)
			}
			if test.absentKey != "" {
				_, ok := os.LookupEnv(test.absentKey)
				assert.False(t, ok)
			}
		})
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
	require.NoError(t, os.WriteFile(".env", []byte(file), 0600))

	values, err := env.ReadFile(".env")
	require.NoError(t, err)
	assert.Equal(t, "blue", values["LUNA_TEST_COLOR"])
	assert.Equal(t, "blue||default|$HOME", values["LUNA_TEST_MESSAGE"])
	_, ok := os.LookupEnv("LUNA_TEST_COLOR")
	assert.False(t, ok)
	_, ok = os.LookupEnv("LUNA_TEST_MESSAGE")
	assert.False(t, ok)
}

func TestLoadRejectsInvalidInputBeforeExport(t *testing.T) {
	tests := []struct {
		name  string
		input string
	}{
		{name: "nul byte", input: "BAD=bad\x00value"},
		{name: "leading digit", input: "1BAD=value"},
		{name: "invalid key character", input: "BAD!=value"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			unset(t, "LUNA_TEST_FIRST")
			require.NoError(t, os.WriteFile(".env", []byte("LUNA_TEST_FIRST=ok\n"+test.input), 0600))

			err := env.Load(".env")
			require.Error(t, err)
			_, ok := os.LookupEnv("LUNA_TEST_FIRST")
			assert.False(t, ok)
		})
	}
}

func TestReadFileParsesSyntax(t *testing.T) {
	tests := []struct {
		name string
		src  string
		want map[string]string
	}{
		{
			name: "bom comments crlf and export",
			src:  "\uFEFF# comment\r\n  host = luna  \r\nexport\tport=9000\r\n\t# tail\r\n",
			want: map[string]string{"host": "luna", "port": "9000"},
		},
		{
			name: "unquoted values and inline comments",
			src:  "PLAIN=value # comment\nHASH=a#b\nLEADING=#tag\nTRAILING=  spaced\t \nEMPTY=\nTAB=value\t#note\n",
			want: map[string]string{
				"PLAIN":    "value",
				"HASH":     "a#b",
				"LEADING":  "#tag",
				"TRAILING": "spaced",
				"EMPTY":    "",
				"TAB":      "value",
			},
		},
		{
			name: "single quoted literal and multiline",
			src:  "SINGLE='line one\nline two $HOME # literal' # comment\nONE='value' # comment\n",
			want: map[string]string{
				"SINGLE": "line one\nline two $HOME # literal",
				"ONE":    "value",
			},
		},
		{
			name: "double quoted escapes",
			src:  "DOUBLE=\"line1\\nline2\\tindented\\r\\\\ \\\" \\' \\$HOME \\$ \\q\"\n",
			want: map[string]string{
				"DOUBLE": "line1\nline2\tindented\r\\ \" ' $HOME $ \\q",
			},
		},
		{
			name: "double quoted multiline and continuation",
			src:  "JOINED=\"first \\\nsecond\"\nQUOTED=\"alpha\nbeta\"\n",
			want: map[string]string{
				"JOINED": "first second",
				"QUOTED": "alpha\nbeta",
			},
		},
		{
			name: "supported names and export prefix",
			src:  "APP.NAME=one\r\nAPP-NAME=two\r\nexport=1\r\nexported=2\r\n",
			want: map[string]string{
				"APP.NAME": "one",
				"APP-NAME": "two",
				"export":   "1",
				"exported": "2",
			},
		},
		{
			name: "formfeed and vertical tab",
			src:  "\fKEY\v=\fvalue\n",
			want: map[string]string{"KEY": "value"},
		},
		{
			name: "redefinition and no final newline",
			src:  "KEY=one\nKEY=two",
			want: map[string]string{"KEY": "two"},
		},
		{
			name: "quoted value with trailing comment at eof",
			src:  "KEY='value' # tail",
			want: map[string]string{"KEY": "value"},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := env.ReadFile(writeDotenv(t, test.src))
			require.NoError(t, err)
			assert.Equal(t, test.want, got)
		})
	}
}

func TestReadFileExpandsVariables(t *testing.T) {
	keys := []string{
		"LUNA_TEST_ENV_HOST",
		"LUNA_TEST_ENV_URL",
		"LUNA_TEST_ENV_NAME",
		"LUNA_TEST_ENV_VALUE",
		"LUNA_TEST_ENV_EMPTY",
		"LUNA_TEST_ENV_MISSING",
		"LUNA_TEST_ENV_NESTED",
		"LUNA_TEST_ENV_UNSET",
		"LUNA_TEST_ENV_DASH",
		"LUNA_TEST_ENV_COLON",
		"LUNA_TEST_ENV_MISSING_DASH",
		"LUNA_TEST_ENV_TRAILING",
		"LUNA_TEST_ENV_DOLLAR",
		"LUNA_TEST_ENV_BRACE",
		"LUNA_TEST_ENV_BARE",
		"LUNA_TEST_ENV_PART_A_B",
		"LUNA_TEST_ENV_PART",
		"LUNA_TEST_ENV_CHAIN",
		"LUNA_TEST_ENV_EXPANDED",
	}
	tests := []struct {
		name string
		env  map[string]string
		src  string
		want map[string]string
	}{
		{
			name: "environment takes precedence over file variables",
			env: map[string]string{
				"LUNA_TEST_ENV_HOST":  "envhost",
				"LUNA_TEST_ENV_NAME":  "process",
				"LUNA_TEST_ENV_EMPTY": "",
			},
			src: "LUNA_TEST_ENV_NAME=file\n" +
				"LUNA_TEST_ENV_VALUE=$LUNA_TEST_ENV_NAME\n" +
				"LUNA_TEST_ENV_URL=https://${LUNA_TEST_ENV_HOST}:${LUNA_TEST_ENV_EMPTY:-9000}\n",
			want: map[string]string{
				"LUNA_TEST_ENV_NAME":  "file",
				"LUNA_TEST_ENV_VALUE": "process",
				"LUNA_TEST_ENV_URL":   "https://envhost:9000",
			},
		},
		{
			name: "fallbacks missing variables and dollar forms",
			env:  map[string]string{"LUNA_TEST_ENV_EMPTY": ""},
			src: "LUNA_TEST_ENV_UNSET=${LUNA_TEST_ENV_MISSING}\n" +
				"LUNA_TEST_ENV_DASH=${LUNA_TEST_ENV_EMPTY-fallback}\n" +
				"LUNA_TEST_ENV_COLON=${LUNA_TEST_ENV_EMPTY:-fallback}\n" +
				"LUNA_TEST_ENV_MISSING_DASH=${LUNA_TEST_ENV_MISSING-fallback}\n" +
				"LUNA_TEST_ENV_NESTED=${LUNA_TEST_ENV_MISSING:-nested}\n" +
				"LUNA_TEST_ENV_TRAILING=tail$\n" +
				"LUNA_TEST_ENV_DOLLAR=$1$$\n" +
				"LUNA_TEST_ENV_BRACE=${LUNA_TEST_ENV_MISSING\n" +
				"LUNA_TEST_ENV_BARE=$LUNA_TEST_ENV_MISSING\n" +
				"LUNA_TEST_ENV_PART_A_B=parts\n" +
				"LUNA_TEST_ENV_PART=$LUNA_TEST_ENV_PART_A_B-suffix\n",
			want: map[string]string{
				"LUNA_TEST_ENV_UNSET":        "",
				"LUNA_TEST_ENV_DASH":         "",
				"LUNA_TEST_ENV_COLON":        "fallback",
				"LUNA_TEST_ENV_MISSING_DASH": "fallback",
				"LUNA_TEST_ENV_NESTED":       "nested",
				"LUNA_TEST_ENV_TRAILING":     "tail$",
				"LUNA_TEST_ENV_DOLLAR":       "$1$$",
				"LUNA_TEST_ENV_BRACE":        "${LUNA_TEST_ENV_MISSING",
				"LUNA_TEST_ENV_BARE":         "",
				"LUNA_TEST_ENV_PART_A_B":     "parts",
				"LUNA_TEST_ENV_PART":         "parts-suffix",
			},
		},
		{
			name: "file variables can build on earlier values",
			src: "LUNA_TEST_ENV_CHAIN=base\n" +
				"LUNA_TEST_ENV_CHAIN=$LUNA_TEST_ENV_CHAIN-next\n" +
				"LUNA_TEST_ENV_EXPANDED=prefix-${LUNA_TEST_ENV_CHAIN}\n",
			want: map[string]string{
				"LUNA_TEST_ENV_CHAIN":    "base-next",
				"LUNA_TEST_ENV_EXPANDED": "prefix-base-next",
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			for _, key := range keys {
				unset(t, key)
			}
			for key, value := range test.env {
				t.Setenv(key, value)
			}

			got, err := env.ReadFile(writeDotenv(t, test.src))
			require.NoError(t, err)
			assert.Equal(t, test.want, got)
		})
	}
}

func TestReadFileErrors(t *testing.T) {
	tests := []struct {
		name    string
		content string
		wantErr string
		missing bool
	}{
		{name: "missing file", missing: true},
		{name: "nul byte", content: "GOOD=1\nBAD=a\x00b\n", wantErr: "unexpected NUL byte"},
		{name: "empty key", content: "=value", wantErr: "line 1: expected a variable name"},
		{name: "leading digit key", content: "1BAD=value", wantErr: "line 1: invalid variable name \"1BAD\""},
		{name: "invalid key character", content: "BAD!=value", wantErr: "line 1: invalid variable name \"BAD!\""},
		{name: "non ascii key", content: "名字=value", wantErr: "line 1: invalid variable name \"名字\""},
		{name: "missing equals at eof", content: "KEY\n", wantErr: "line 1: expected '=' after \"KEY\""},
		{name: "missing equals with value", content: "KEY value\n", wantErr: "line 1: expected '=' after \"KEY\""},
		{name: "bare carriage return", content: "KEY\r=value\n", wantErr: "line 1: expected '=' after \"KEY\""},
		{name: "invalid key on second line", content: "FIRST=ok\n1BAD=x\n", wantErr: "line 2: invalid variable name \"1BAD\""},
		{name: "unterminated double quote", content: "KEY=\"unterminated", wantErr: "line 1: unterminated quoted value"},
		{name: "unterminated single quote", content: "KEY='unterminated\nNEXT=ok\n", wantErr: "line 1: unterminated quoted value"},
		{name: "trailing escape", content: "KEY=\"abc\\", wantErr: "line 1: unterminated quoted value"},
		{name: "junk after double quote", content: "KEY=\"value\" trailing", wantErr: "line 1: unexpected character 't' after quoted value"},
		{name: "junk after single quote", content: "KEY='value'x", wantErr: "line 1: unexpected character 'x' after quoted value"},
		{name: "error reports starting line", content: "FIRST=ok\nKEY=\"first\nsecond\"x\n", wantErr: "line 2: unexpected character 'x' after quoted value"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), ".env")
			if !test.missing {
				require.NoError(t, os.WriteFile(path, []byte(test.content), 0600))
			}

			got, err := env.ReadFile(path)
			assert.Nil(t, got)
			require.Error(t, err)
			if test.missing {
				assert.ErrorIs(t, err, os.ErrNotExist)
				return
			}
			assert.ErrorContains(t, err, path)
			assert.ErrorContains(t, err, test.wantErr)
		})
	}
}

func writeDotenv(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), ".env")
	require.NoError(t, os.WriteFile(path, []byte(content), 0600))
	return path
}
