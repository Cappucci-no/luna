package rest_test

import (
	"bytes"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Cappucci-no/luna/rest"
	"github.com/Cappucci-no/luna/validation"
	"github.com/Cappucci-no/luna/validation/rule"
)

type (
	bindUser struct {
		Name   string      `json:"name" xml:"name" form:"name"`
		Age    int         `json:"age" xml:"age" form:"age"`
		Nested *bindNested `json:"nested,omitempty"`
	}

	bindNested struct {
		City string `json:"city"`
	}

	bindLabel string

	bindValue struct {
		Int8    int8      `query:"int8"`
		Uint8   uint8     `query:"uint8"`
		Uint    uint      `query:"uint"`
		Float32 float32   `query:"float32"`
		Float64 float64   `query:"float64"`
		Label   bindLabel `query:"label"`
		Ptr     *int      `query:"ptr"`
		Ints    *[]int    `query:"ints"`
	}

	bindNumbers struct {
		Int     int         `query:"int"`
		Int8    int8        `query:"int8"`
		Int16   int16       `query:"int16"`
		Int32   int32       `query:"int32"`
		Int64   int64       `query:"int64"`
		Uint    uint        `query:"uint"`
		Uint8   uint8       `query:"uint8"`
		Uint16  uint16      `query:"uint16"`
		Uint32  uint32      `query:"uint32"`
		Uint64  uint64      `query:"uint64"`
		Float32 float32     `query:"float32"`
		Float64 float64     `query:"float64"`
		Bool    bool        `query:"bool"`
		Label   bindLabel   `query:"label"`
		At      time.Time   `query:"at"`
		IP      net.IP      `query:"ip"`
		Ptr     *int        `query:"ptr"`
		Double  **int       `query:"double"`
		Slice   []int       `query:"slice"`
		Times   []time.Time `query:"times"`
	}

	bindQueryParams struct {
		Name   string    `query:"name"`
		Age    int       `query:"age"`
		Active bool      `query:"active"`
		Score  float64   `query:"score"`
		Tags   []string  `query:"tag"`
		Nums   []int     `query:"num"`
		Limit  *int      `query:"limit"`
		At     time.Time `query:"at"`
		Skip   string    `query:"-"`
		Plain  string
		hidden string `query:"hidden"`
	}

	bindHeaderParams struct {
		Token   string   `header:"x-token"`
		Accept  []string `header:"Accept"`
		Retries *int     `header:"X-Retries"`
		Empty   *string  `header:"X-Empty"`
		Skip    string   `header:"-"`
		Plain   string
		hidden  string `header:"X-Hidden"`
	}

	bindCookieParams struct {
		Session  string   `cookie:"session"`
		Roles    []string `cookie:"role"`
		Remember *bool    `cookie:"remember"`
		Skip     string   `cookie:"-"`
		Plain    string
		hidden   string `cookie:"hidden"`
	}

	bindPathParams struct {
		ID    int    `path:"id"`
		Slug  string `path:"slug"`
		Code  *uint8 `path:"code"`
		Skip  string `path:"-"`
		Plain string
	}

	bindFormParams struct {
		Name  string   `form:"name"`
		Age   int      `form:"age"`
		Tags  []string `form:"tag"`
		Limit *int     `form:"limit"`
		Skip  string   `form:"-"`
		Plain string
	}

	bindXMLUser struct {
		Name string `xml:"name"`
		Age  int    `xml:"age"`
		Fn   func() `xml:"fn"`
	}

	bindValidated struct {
		Name  string `json:"name" xml:"name" form:"name"`
		Email string `json:"email" xml:"email" form:"email"`
	}

	bindUploadForm struct {
		Title    string         `form:"title"`
		Avatar   *rest.Upload   `form:"avatar" json:"wrong"`
		Gallery  []*rest.Upload `form:"gallery"`
		Files    []*rest.Upload `json:"files"`
		Fallback []*rest.Upload `json:"attachments,omitempty"`
		Skipped  *rest.Upload   `form:"-"`
		Plain    *rest.Upload
		Ignored  string `form:"avatar"`
	}

	bindUploadSummary struct {
		Title      string   `json:"title"`
		Avatar     string   `json:"avatar"`
		AvatarBody string   `json:"avatarBody"`
		Gallery    []string `json:"gallery"`
		Files      []string `json:"files"`
		Fallback   []string `json:"fallback"`
		Skipped    bool     `json:"skipped"`
		Plain      bool     `json:"plain"`
		Ignored    string   `json:"ignored"`
	}

	bindFile struct {
		field   string
		name    string
		content string
	}

	bindReader struct {
		err error
	}

	bindTimeoutError struct{}

	bindNetworkError struct{}

	bindUnsupportedXML struct{}
)

func (l *bindLabel) UnmarshalText(text []byte) error {
	if string(text) == "bad" {
		return errors.New("invalid label")
	}
	*l = bindLabel(strings.ToUpper(string(text)))
	return nil
}

func (v *bindValidated) Rules() validation.Rules {
	return validation.For(v,
		rule.Field(&v.Name, rule.Required),
		rule.Field(&v.Email, rule.Required, rule.Email),
	)
}

func (r bindReader) Read([]byte) (int, error) {
	return 0, r.err
}

func (bindTimeoutError) Error() string   { return "bind timeout" }
func (bindTimeoutError) Timeout() bool   { return true }
func (bindTimeoutError) Temporary() bool { return true }

func (bindNetworkError) Error() string   { return "bind network failure" }
func (bindNetworkError) Timeout() bool   { return false }
func (bindNetworkError) Temporary() bool { return false }

func (*bindUnsupportedXML) UnmarshalXML(*xml.Decoder, xml.StartElement) error {
	return &xml.UnsupportedTypeError{Type: reflect.TypeFor[func()]()}
}

func bindPtr[T any](value T) *T {
	return &value
}

func bindSlicePtr(values ...int) *[]int {
	return &values
}

func bindMultipart(t *testing.T, build func(*multipart.Writer)) (contentType, body string) {
	t.Helper()

	var buf bytes.Buffer
	writer := multipart.NewWriter(&buf)
	build(writer)
	require.NoError(t, writer.Close())

	return writer.FormDataContentType(), buf.String()
}

func bindUploadNames(uploads []*rest.Upload) []string {
	if uploads == nil {
		return nil
	}

	names := make([]string, len(uploads))
	for i, upload := range uploads {
		names[i] = upload.Name()
	}
	return names
}

func bindErrText(err error) string {
	var restErr rest.Error
	if errors.As(err, &restErr) && restErr.Err != nil {
		return restErr.Err.Error()
	}
	if err == nil {
		return ""
	}
	return err.Error()
}

func TestBindIntoByMediaType(t *testing.T) {
	multipartType, multipartBody := bindMultipart(t, func(w *multipart.Writer) {
		require.NoError(t, w.WriteField("name", "luna"))
		require.NoError(t, w.WriteField("age", "3"))
	})

	tests := []struct {
		name        string
		contentType string
		body        string
		generic     bool
		want        bindUser
		wantStatus  int
	}{
		{
			name:        "JSON into",
			contentType: "application/json",
			body:        `{"name":"luna","age":3}`,
			want:        bindUser{Name: "luna", Age: 3},
			wantStatus:  http.StatusOK,
		},
		{
			name:        "JSON with charset",
			contentType: "application/json; charset=utf-8",
			body:        `{"name":"luna","age":3}`,
			want:        bindUser{Name: "luna", Age: 3},
			wantStatus:  http.StatusOK,
		},
		{
			name:        "vendor JSON suffix",
			contentType: "application/vnd.luna+json",
			body:        `{"name":"luna","age":3}`,
			want:        bindUser{Name: "luna", Age: 3},
			wantStatus:  http.StatusOK,
		},
		{
			name:        "JSON generic",
			contentType: "application/json",
			body:        `{"name":"luna","age":3}`,
			generic:     true,
			want:        bindUser{Name: "luna", Age: 3},
			wantStatus:  http.StatusOK,
		},
		{
			name:        "XML application",
			contentType: "application/xml",
			body:        `<user><name>luna</name><age>3</age></user>`,
			want:        bindUser{Name: "luna", Age: 3},
			wantStatus:  http.StatusOK,
		},
		{
			name:        "XML text",
			contentType: "text/xml; charset=utf-8",
			body:        `<user><name>luna</name><age>3</age></user>`,
			want:        bindUser{Name: "luna", Age: 3},
			wantStatus:  http.StatusOK,
		},
		{
			name:        "vendor XML suffix",
			contentType: "application/vnd.luna+xml",
			body:        `<user><name>luna</name><age>3</age></user>`,
			want:        bindUser{Name: "luna", Age: 3},
			wantStatus:  http.StatusOK,
		},
		{
			name:        "XML generic",
			contentType: "application/xml",
			body:        `<user><name>luna</name><age>3</age></user>`,
			generic:     true,
			want:        bindUser{Name: "luna", Age: 3},
			wantStatus:  http.StatusOK,
		},
		{
			name:        "urlencoded form",
			contentType: "application/x-www-form-urlencoded",
			body:        `name=luna&age=3`,
			want:        bindUser{Name: "luna", Age: 3},
			wantStatus:  http.StatusOK,
		},
		{
			name:        "urlencoded form with charset",
			contentType: "application/x-www-form-urlencoded; charset=utf-8",
			body:        `name=luna&age=3`,
			want:        bindUser{Name: "luna", Age: 3},
			wantStatus:  http.StatusOK,
		},
		{
			name:        "multipart form",
			contentType: multipartType,
			body:        multipartBody,
			want:        bindUser{Name: "luna", Age: 3},
			wantStatus:  http.StatusOK,
		},
		{
			name:        "form generic",
			contentType: "application/x-www-form-urlencoded",
			body:        `name=luna&age=3`,
			generic:     true,
			want:        bindUser{Name: "luna", Age: 3},
			wantStatus:  http.StatusOK,
		},
		{
			name:        "unsupported media type",
			contentType: "text/plain",
			body:        "luna",
			wantStatus:  http.StatusUnsupportedMediaType,
		},
		{
			name:       "missing content type",
			body:       `{"name":"luna"}`,
			wantStatus: http.StatusUnsupportedMediaType,
		},
		{
			name:        "invalid content type",
			contentType: "application/json; charset=",
			body:        `{"name":"luna"}`,
			wantStatus:  http.StatusUnsupportedMediaType,
		},
		{
			name:        "malformed JSON",
			contentType: "application/json",
			body:        `{"name":`,
			wantStatus:  http.StatusBadRequest,
		},
		{
			name:        "malformed XML",
			contentType: "application/xml",
			body:        `<user><name>luna`,
			wantStatus:  http.StatusBadRequest,
		},
		{
			name:        "malformed form",
			contentType: "application/x-www-form-urlencoded",
			body:        `name=%zz`,
			wantStatus:  http.StatusBadRequest,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			engine := newEngine(testOptions{Routes: func(r *rest.Router) {
				r.Post("/", func(c *rest.Context) error {
					var (
						got bindUser
						err error
					)
					if test.generic {
						got, err = c.Req.Bind[bindUser]()
					} else {
						err = c.Req.BindInto(&got)
					}
					if err != nil {
						return err
					}
					return c.JSON(got)
				})
			}})

			resp := serve(engine, http.MethodPost, "/", test.contentType, test.body)
			require.Equal(t, test.wantStatus, resp.Code, resp.Body.String())
			if test.wantStatus == http.StatusOK {
				assert.JSONEq(t, fmt.Sprintf(`{"name":%q,"age":%d}`, test.want.Name, test.want.Age), resp.Body.String())
				return
			}
			assert.JSONEq(t, fmt.Sprintf(`{"message":%q}`, http.StatusText(test.wantStatus)), resp.Body.String())
		})
	}
}

func TestBindJSON(t *testing.T) {
	tests := []struct {
		name            string
		body            string
		decode          func(c *rest.Context) (bindUser, error)
		want            bindUser
		wantStatus      int
		wantErrContains string
	}{
		{
			name: "BindJSONInto ignores unknown fields by default",
			body: `{"name":"luna","extra":true}`,
			decode: func(c *rest.Context) (bindUser, error) {
				var got bindUser
				err := c.Req.BindJSONInto(&got)
				return got, err
			},
			want:       bindUser{Name: "luna"},
			wantStatus: http.StatusNoContent,
		},
		{
			name: "BindJSON generic ignores unknown fields by default",
			body: `{"name":"luna","extra":true}`,
			decode: func(c *rest.Context) (bindUser, error) {
				return c.Req.BindJSON[bindUser]()
			},
			want:       bindUser{Name: "luna"},
			wantStatus: http.StatusNoContent,
		},
		{
			name: "BindInto ignores unknown fields by default",
			body: `{"name":"luna","extra":true}`,
			decode: func(c *rest.Context) (bindUser, error) {
				var got bindUser
				err := c.Req.BindInto(&got)
				return got, err
			},
			want:       bindUser{Name: "luna"},
			wantStatus: http.StatusNoContent,
		},
		{
			name: "Bind generic ignores unknown fields by default",
			body: `{"name":"luna","extra":true}`,
			decode: func(c *rest.Context) (bindUser, error) {
				return c.Req.Bind[bindUser]()
			},
			want:       bindUser{Name: "luna"},
			wantStatus: http.StatusNoContent,
		},
		{
			name: "nested unknown field ignored by default",
			body: `{"name":"luna","nested":{"city":"Paris","extra":true}}`,
			decode: func(c *rest.Context) (bindUser, error) {
				var got bindUser
				err := c.Req.BindJSONInto(&got)
				return got, err
			},
			want:       bindUser{Name: "luna", Nested: &bindNested{City: "Paris"}},
			wantStatus: http.StatusNoContent,
		},
		{
			name: "DisallowUnknownJSONFields rejects unknown field",
			body: `{"name":"luna","extra":true}`,
			decode: func(c *rest.Context) (bindUser, error) {
				var got bindUser
				err := c.Req.BindJSONInto(&got, rest.DecodeOptions{DisallowUnknownJSONFields: true})
				return got, err
			},
			wantStatus:      http.StatusBadRequest,
			wantErrContains: `json: unknown field "extra"`,
		},
		{
			name: "DisallowUnknownJSONFields through BindJSON",
			body: `{"name":"luna","extra":true}`,
			decode: func(c *rest.Context) (bindUser, error) {
				return c.Req.BindJSON[bindUser](rest.DecodeOptions{DisallowUnknownJSONFields: true})
			},
			wantStatus:      http.StatusBadRequest,
			wantErrContains: `json: unknown field "extra"`,
		},
		{
			name: "DisallowUnknownJSONFields through BindInto",
			body: `{"name":"luna","extra":true}`,
			decode: func(c *rest.Context) (bindUser, error) {
				var got bindUser
				err := c.Req.BindInto(&got, rest.DecodeOptions{DisallowUnknownJSONFields: true})
				return got, err
			},
			wantStatus:      http.StatusBadRequest,
			wantErrContains: `json: unknown field "extra"`,
		},
		{
			name: "DisallowUnknownJSONFields through Bind",
			body: `{"name":"luna","extra":true}`,
			decode: func(c *rest.Context) (bindUser, error) {
				return c.Req.Bind[bindUser](rest.DecodeOptions{DisallowUnknownJSONFields: true})
			},
			wantStatus:      http.StatusBadRequest,
			wantErrContains: `json: unknown field "extra"`,
		},
		{
			name: "nested unknown field rejected",
			body: `{"name":"luna","nested":{"city":"Paris","extra":true}}`,
			decode: func(c *rest.Context) (bindUser, error) {
				var got bindUser
				err := c.Req.BindJSONInto(&got, rest.DecodeOptions{DisallowUnknownJSONFields: true})
				return got, err
			},
			wantStatus:      http.StatusBadRequest,
			wantErrContains: `json: unknown field "extra"`,
		},
		{
			name: "last option wins when disabling strict mode",
			body: `{"name":"luna","extra":true}`,
			decode: func(c *rest.Context) (bindUser, error) {
				var got bindUser
				err := c.Req.BindJSONInto(&got,
					rest.DecodeOptions{DisallowUnknownJSONFields: true},
					rest.DecodeOptions{},
				)
				return got, err
			},
			want:       bindUser{Name: "luna"},
			wantStatus: http.StatusNoContent,
		},
		{
			name: "last option wins when enabling strict mode",
			body: `{"name":"luna","extra":true}`,
			decode: func(c *rest.Context) (bindUser, error) {
				var got bindUser
				err := c.Req.BindJSONInto(&got,
					rest.DecodeOptions{},
					rest.DecodeOptions{DisallowUnknownJSONFields: true},
				)
				return got, err
			},
			wantStatus:      http.StatusBadRequest,
			wantErrContains: `json: unknown field "extra"`,
		},
		{
			name: "strict mode accepts known fields",
			body: `{"name":"luna","nested":{"city":"Paris"}}`,
			decode: func(c *rest.Context) (bindUser, error) {
				return c.Req.BindJSON[bindUser](rest.DecodeOptions{DisallowUnknownJSONFields: true})
			},
			want:       bindUser{Name: "luna", Nested: &bindNested{City: "Paris"}},
			wantStatus: http.StatusNoContent,
		},
		{
			name: "trailing whitespace accepted",
			body: "{\"name\":\"luna\"}\n\t ",
			decode: func(c *rest.Context) (bindUser, error) {
				var got bindUser
				err := c.Req.BindJSONInto(&got)
				return got, err
			},
			want:       bindUser{Name: "luna"},
			wantStatus: http.StatusNoContent,
		},
		{
			name: "JSON null leaves zero value",
			body: `null`,
			decode: func(c *rest.Context) (bindUser, error) {
				var got bindUser
				err := c.Req.BindJSONInto(&got)
				return got, err
			},
			want:       bindUser{},
			wantStatus: http.StatusNoContent,
		},
		{
			name: "multiple JSON values rejected",
			body: `{"name":"luna"}{"name":"copy"}`,
			decode: func(c *rest.Context) (bindUser, error) {
				var got bindUser
				err := c.Req.BindJSONInto(&got)
				return got, err
			},
			wantStatus:      http.StatusBadRequest,
			wantErrContains: "multiple JSON values",
		},
		{
			name: "trailing garbage rejected",
			body: `{"name":"luna"} oops`,
			decode: func(c *rest.Context) (bindUser, error) {
				var got bindUser
				err := c.Req.BindJSONInto(&got)
				return got, err
			},
			wantStatus:      http.StatusBadRequest,
			wantErrContains: "invalid character",
		},
		{
			name: "empty body rejected",
			body: ``,
			decode: func(c *rest.Context) (bindUser, error) {
				var got bindUser
				err := c.Req.BindJSONInto(&got)
				return got, err
			},
			wantStatus:      http.StatusBadRequest,
			wantErrContains: "EOF",
		},
		{
			name: "malformed JSON rejected",
			body: `{"name":`,
			decode: func(c *rest.Context) (bindUser, error) {
				var got bindUser
				err := c.Req.BindJSONInto(&got)
				return got, err
			},
			wantStatus:      http.StatusBadRequest,
			wantErrContains: "unexpected EOF",
		},
		{
			name: "field type mismatch rejected",
			body: `{"name":42}`,
			decode: func(c *rest.Context) (bindUser, error) {
				var got bindUser
				err := c.Req.BindJSONInto(&got)
				return got, err
			},
			wantStatus:      http.StatusBadRequest,
			wantErrContains: "cannot unmarshal number",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var (
				got    bindUser
				gotErr error
			)
			engine := newEngine(testOptions{Routes: func(r *rest.Router) {
				r.Post("/", func(c *rest.Context) error {
					got, gotErr = test.decode(c)
					if gotErr != nil {
						return gotErr
					}
					return c.NoContent()
				})
			}})

			resp := serve(engine, http.MethodPost, "/", "application/json", test.body)
			assert.Equal(t, test.wantStatus, resp.Code)
			if test.wantStatus == http.StatusNoContent {
				require.NoError(t, gotErr)
				assert.Equal(t, test.want, got)
				return
			}

			require.Error(t, gotErr)
			var restErr rest.Error
			require.ErrorAs(t, gotErr, &restErr)
			assert.Equal(t, test.wantStatus, restErr.Status)
			if test.wantErrContains != "" {
				assert.Contains(t, bindErrText(gotErr), test.wantErrContains)
			}
		})
	}
}

func TestBindXML(t *testing.T) {
	decodeInto := func(c *rest.Context) (bindXMLUser, error) {
		var got bindXMLUser
		err := c.Req.BindXMLInto(&got)
		return got, err
	}
	decodeGeneric := func(c *rest.Context) (bindXMLUser, error) {
		return c.Req.BindXML[bindXMLUser]()
	}
	decodeBindInto := func(c *rest.Context) (bindXMLUser, error) {
		var got bindXMLUser
		err := c.Req.BindInto(&got, rest.DecodeOptions{DisallowUnknownJSONFields: true})
		return got, err
	}
	decodeBindGeneric := func(c *rest.Context) (bindXMLUser, error) {
		return c.Req.Bind[bindXMLUser](rest.DecodeOptions{DisallowUnknownJSONFields: true})
	}

	valid := `<user><name>luna</name><age>3</age></user>`

	tests := []struct {
		name            string
		contentType     string
		body            string
		decode          func(c *rest.Context) (bindXMLUser, error)
		want            bindXMLUser
		wantStatus      int
		wantErrContains string
	}{
		{
			name:        "BindXMLInto",
			contentType: "application/xml",
			body:        valid,
			decode:      decodeInto,
			want:        bindXMLUser{Name: "luna", Age: 3},
			wantStatus:  http.StatusNoContent,
		},
		{
			name:        "BindXML generic",
			contentType: "application/xml",
			body:        valid,
			decode:      decodeGeneric,
			want:        bindXMLUser{Name: "luna", Age: 3},
			wantStatus:  http.StatusNoContent,
		},
		{
			name:        "BindInto application xml ignores JSON-only options",
			contentType: "application/xml",
			body:        valid,
			decode:      decodeBindInto,
			want:        bindXMLUser{Name: "luna", Age: 3},
			wantStatus:  http.StatusNoContent,
		},
		{
			name:        "BindInto vendor xml",
			contentType: "application/vnd.luna+xml",
			body:        valid,
			decode:      decodeBindInto,
			want:        bindXMLUser{Name: "luna", Age: 3},
			wantStatus:  http.StatusNoContent,
		},
		{
			name:        "Bind generic xml ignores JSON-only options",
			contentType: "text/xml",
			body:        valid,
			decode:      decodeBindGeneric,
			want:        bindXMLUser{Name: "luna", Age: 3},
			wantStatus:  http.StatusNoContent,
		},
		{
			name:        "trailing whitespace and comment accepted",
			contentType: "application/xml",
			body:        valid + " \n<!-- done -->\n",
			decode:      decodeInto,
			want:        bindXMLUser{Name: "luna", Age: 3},
			wantStatus:  http.StatusNoContent,
		},
		{
			name:            "trailing element rejected",
			contentType:     "application/xml",
			body:            valid + `<extra/>`,
			decode:          decodeInto,
			wantStatus:      http.StatusBadRequest,
			wantErrContains: "unexpected content after XML document",
		},
		{
			name:            "trailing text rejected",
			contentType:     "application/xml",
			body:            valid + `junk`,
			decode:          decodeInto,
			wantStatus:      http.StatusBadRequest,
			wantErrContains: "unexpected content after XML document",
		},
		{
			name:            "trailing processing instruction rejected",
			contentType:     "application/xml",
			body:            valid + `<?next?>`,
			decode:          decodeInto,
			wantStatus:      http.StatusBadRequest,
			wantErrContains: "unexpected content after XML document",
		},
		{
			name:        "trailing malformed token rejected",
			contentType: "application/xml",
			body:        valid + `<`,
			decode:      decodeInto,
			wantStatus:  http.StatusBadRequest,
		},
		{
			name:        "empty body rejected",
			contentType: "application/xml",
			body:        ``,
			decode:      decodeInto,
			wantStatus:  http.StatusBadRequest,
		},
		{
			name:        "malformed XML rejected",
			contentType: "application/xml",
			body:        `<user><name>luna`,
			decode:      decodeInto,
			wantStatus:  http.StatusBadRequest,
		},
		{
			name:            "mismatched tags rejected",
			contentType:     "application/xml",
			body:            `<user><name>luna</age></user>`,
			decode:          decodeInto,
			wantStatus:      http.StatusBadRequest,
			wantErrContains: "XML syntax error",
		},
		{
			name:            "invalid integer field rejected",
			contentType:     "application/xml",
			body:            `<user><name>luna</name><age>abc</age></user>`,
			decode:          decodeInto,
			wantStatus:      http.StatusBadRequest,
			wantErrContains: "strconv.ParseInt",
		},
		{
			name:            "unsupported decoder field kind rejected",
			contentType:     "application/xml",
			body:            `<user><fn>x</fn></user>`,
			decode:          decodeInto,
			wantStatus:      http.StatusBadRequest,
			wantErrContains: "unknown type func()",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var (
				got    bindXMLUser
				gotErr error
			)
			engine := newEngine(testOptions{Routes: func(r *rest.Router) {
				r.Post("/", func(c *rest.Context) error {
					got, gotErr = test.decode(c)
					if gotErr != nil {
						return gotErr
					}
					return c.NoContent()
				})
			}})

			req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(test.body))
			req.Header.Set("Content-Type", test.contentType)
			resp := pass(t, engine, req)

			assert.Equal(t, test.wantStatus, resp.Code)
			if test.wantStatus == http.StatusNoContent {
				require.NoError(t, gotErr)
				assert.Equal(t, test.want, got)
				return
			}

			require.Error(t, gotErr)
			var restErr rest.Error
			require.ErrorAs(t, gotErr, &restErr)
			assert.Equal(t, test.wantStatus, restErr.Status)
			if test.wantErrContains != "" {
				assert.Contains(t, bindErrText(gotErr), test.wantErrContains)
			}
		})
	}
}

func TestBindXMLPreservesUnsupportedTypeError(t *testing.T) {
	var gotErr error
	engine := newEngine(testOptions{Routes: func(r *rest.Router) {
		r.Post("/", func(c *rest.Context) error {
			var dst struct {
				Value bindUnsupportedXML `xml:"value"`
			}
			gotErr = c.Req.BindXMLInto(&dst)
			return c.NoContent()
		})
	}})

	resp := serve(engine, http.MethodPost, "/", "application/xml", `<root><value/></root>`)
	require.Equal(t, http.StatusNoContent, resp.Code)
	require.Error(t, gotErr)

	var unsupported *xml.UnsupportedTypeError
	require.ErrorAs(t, gotErr, &unsupported)
	var restErr rest.Error
	assert.False(t, errors.As(gotErr, &restErr))
}

func TestBindQuery(t *testing.T) {
	at := time.Date(2026, 12, 25, 15, 58, 8, 0, time.UTC)

	tests := []struct {
		name            string
		target          string
		body            string
		contentType     string
		generic         bool
		initial         bindQueryParams
		want            bindQueryParams
		wantStatus      int
		wantErrContains string
	}{
		{
			name:   "all query parameters",
			target: "/search?name=luna&age=3&active=true&score=1.5&tag=a&tag=b&tag=c&limit=10&at=2026-12-25T15:58:08Z&skip=x&plain=y&hidden=z",
			want: bindQueryParams{
				Name:   "luna",
				Age:    3,
				Active: true,
				Score:  1.5,
				Tags:   []string{"a", "b", "c"},
				Limit:  bindPtr(10),
				At:     at,
			},
			wantStatus: http.StatusNoContent,
		},
		{
			name:       "missing parameters stay zero",
			target:     "/search",
			want:       bindQueryParams{},
			wantStatus: http.StatusNoContent,
		},
		{
			name:   "repeated scalar keeps first value",
			target: "/search?name=first&name=second&limit=7&limit=8",
			want: bindQueryParams{
				Name:  "first",
				Limit: bindPtr(7),
			},
			wantStatus: http.StatusNoContent,
		},
		{
			name:   "repeated slice preserves order",
			target: "/search?tag=b&tag=a&tag=b",
			want: bindQueryParams{
				Tags: []string{"b", "a", "b"},
			},
			wantStatus: http.StatusNoContent,
		},
		{
			name:   "single slice value becomes one element",
			target: "/search?tag=only",
			want: bindQueryParams{
				Tags: []string{"only"},
			},
			wantStatus: http.StatusNoContent,
		},
		{
			name:   "boolean accepts numeric form",
			target: "/search?active=1",
			want: bindQueryParams{
				Active: true,
			},
			wantStatus: http.StatusNoContent,
		},
		{
			name:   "missing fields retain initial values",
			target: "/search?name=luna&skip=other&plain=other",
			initial: bindQueryParams{
				Age:   9,
				Skip:  "keep",
				Plain: "plain",
			},
			want: bindQueryParams{
				Name:  "luna",
				Age:   9,
				Skip:  "keep",
				Plain: "plain",
			},
			wantStatus: http.StatusNoContent,
		},
		{
			name:        "body is not used as query",
			target:      "/search?name=query",
			body:        `name=body&age=9`,
			contentType: "application/x-www-form-urlencoded",
			want: bindQueryParams{
				Name: "query",
			},
			wantStatus: http.StatusNoContent,
		},
		{
			name:    "generic BindQuery",
			target:  "/search?name=generic&age=4",
			generic: true,
			want: bindQueryParams{
				Name: "generic",
				Age:  4,
			},
			wantStatus: http.StatusNoContent,
		},
		{
			name:       "generic BindQuery leaves missing fields zero",
			target:     "/search",
			generic:    true,
			want:       bindQueryParams{},
			wantStatus: http.StatusNoContent,
		},
		{
			name:            "invalid integer rejected",
			target:          "/search?age=abc",
			wantStatus:      http.StatusBadRequest,
			wantErrContains: `query "age"`,
		},
		{
			name:            "integer overflow rejected",
			target:          "/search?age=99999999999999999999",
			wantStatus:      http.StatusBadRequest,
			wantErrContains: `query "age"`,
		},
		{
			name:            "invalid boolean rejected",
			target:          "/search?active=yes",
			wantStatus:      http.StatusBadRequest,
			wantErrContains: `query "active"`,
		},
		{
			name:            "invalid float rejected",
			target:          "/search?score=nope",
			wantStatus:      http.StatusBadRequest,
			wantErrContains: `query "score"`,
		},
		{
			name:            "NaN float rejected",
			target:          "/search?score=NaN",
			wantStatus:      http.StatusBadRequest,
			wantErrContains: "non-finite number",
		},
		{
			name:            "positive infinity rejected",
			target:          "/search?score=%2BInf",
			wantStatus:      http.StatusBadRequest,
			wantErrContains: "non-finite number",
		},
		{
			name:            "invalid time rejected",
			target:          "/search?at=yesterday",
			wantStatus:      http.StatusBadRequest,
			wantErrContains: `query "at"`,
		},
		{
			name:            "invalid numeric slice element rejected",
			target:          "/search?num=1&num=x",
			wantStatus:      http.StatusBadRequest,
			wantErrContains: `query "num"`,
		},
		{
			name:            "malformed query escape rejected",
			target:          "/search?age=%zz",
			wantStatus:      http.StatusBadRequest,
			wantErrContains: "invalid URL escape",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var (
				got    bindQueryParams
				gotErr error
			)
			engine := newEngine(testOptions{Routes: func(r *rest.Router) {
				r.Any("/search", func(c *rest.Context) error {
					got = test.initial
					if test.generic {
						got, gotErr = c.Req.BindQuery[bindQueryParams]()
					} else {
						gotErr = c.Req.BindQueryInto(&got)
					}
					if gotErr != nil {
						return gotErr
					}
					return c.NoContent()
				})
			}})

			req := httptest.NewRequest(http.MethodGet, test.target, strings.NewReader(test.body))
			if test.contentType != "" {
				req.Header.Set("Content-Type", test.contentType)
			}
			resp := pass(t, engine, req)

			assert.Equal(t, test.wantStatus, resp.Code)
			if test.wantStatus == http.StatusNoContent {
				require.NoError(t, gotErr)
				assert.Equal(t, test.want, got)
				return
			}

			require.Error(t, gotErr)
			var restErr rest.Error
			require.ErrorAs(t, gotErr, &restErr)
			assert.Equal(t, test.wantStatus, restErr.Status)
			if test.wantErrContains != "" {
				assert.Contains(t, bindErrText(gotErr), test.wantErrContains)
			}
		})
	}
}

func TestBindHeader(t *testing.T) {
	tests := []struct {
		name            string
		headers         [][2]string
		generic         bool
		want            bindHeaderParams
		wantStatus      int
		wantErrContains string
	}{
		{
			name: "all header parameters",
			headers: [][2]string{
				{"x-token", "secret"},
				{"Accept", "application/json"},
				{"accept", "text/plain"},
				{"X-Retries", "3"},
				{"X-Empty", ""},
				{"X-Hidden", "hidden"},
				{"Skip", "x"},
				{"Plain", "y"},
			},
			want: bindHeaderParams{
				Token:   "secret",
				Accept:  []string{"application/json", "text/plain"},
				Retries: bindPtr(3),
				Empty:   bindPtr(""),
			},
			wantStatus: http.StatusNoContent,
		},
		{
			name:       "missing headers stay zero",
			want:       bindHeaderParams{},
			wantStatus: http.StatusNoContent,
		},
		{
			name: "repeated scalar keeps first value",
			headers: [][2]string{
				{"X-Token", "first"},
				{"x-token", "second"},
			},
			want: bindHeaderParams{
				Token: "first",
			},
			wantStatus: http.StatusNoContent,
		},
		{
			name: "comma separated header is not split",
			headers: [][2]string{
				{"Accept", "application/json, text/plain"},
			},
			want: bindHeaderParams{
				Accept: []string{"application/json, text/plain"},
			},
			wantStatus: http.StatusNoContent,
		},
		{
			name: "empty header value allocates pointer",
			headers: [][2]string{
				{"X-Empty", ""},
			},
			want: bindHeaderParams{
				Empty: bindPtr(""),
			},
			wantStatus: http.StatusNoContent,
		},
		{
			name: "generic BindHeader",
			headers: [][2]string{
				{"X-Token", "generic"},
				{"Accept", "text/plain"},
				{"X-Retries", "5"},
			},
			generic: true,
			want: bindHeaderParams{
				Token:   "generic",
				Accept:  []string{"text/plain"},
				Retries: bindPtr(5),
			},
			wantStatus: http.StatusNoContent,
		},
		{
			name: "invalid integer rejected",
			headers: [][2]string{
				{"X-Retries", "many"},
			},
			wantStatus:      http.StatusBadRequest,
			wantErrContains: `header "X-Retries"`,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var (
				got    bindHeaderParams
				gotErr error
			)
			engine := newEngine(testOptions{Routes: func(r *rest.Router) {
				r.Get("/", func(c *rest.Context) error {
					if test.generic {
						got, gotErr = c.Req.BindHeader[bindHeaderParams]()
					} else {
						gotErr = c.Req.BindHeaderInto(&got)
					}
					if gotErr != nil {
						return gotErr
					}
					return c.NoContent()
				})
			}})

			req := httptest.NewRequest(http.MethodGet, "/", nil)
			for _, header := range test.headers {
				req.Header.Add(header[0], header[1])
			}
			resp := pass(t, engine, req)

			assert.Equal(t, test.wantStatus, resp.Code)
			if test.wantStatus == http.StatusNoContent {
				require.NoError(t, gotErr)
				assert.Equal(t, test.want, got)
				return
			}

			require.Error(t, gotErr)
			var restErr rest.Error
			require.ErrorAs(t, gotErr, &restErr)
			assert.Equal(t, test.wantStatus, restErr.Status)
			if test.wantErrContains != "" {
				assert.Contains(t, bindErrText(gotErr), test.wantErrContains)
			}
		})
	}
}

func TestBindCookie(t *testing.T) {
	tests := []struct {
		name            string
		cookies         []*http.Cookie
		generic         bool
		want            bindCookieParams
		wantStatus      int
		wantErrContains string
	}{
		{
			name: "all cookie parameters",
			cookies: []*http.Cookie{
				{Name: "session", Value: "abc"},
				{Name: "role", Value: "user"},
				{Name: "role", Value: "admin"},
				{Name: "remember", Value: "true"},
				{Name: "skip", Value: "x"},
				{Name: "plain", Value: "y"},
				{Name: "hidden", Value: "z"},
			},
			want: bindCookieParams{
				Session:  "abc",
				Roles:    []string{"user", "admin"},
				Remember: bindPtr(true),
			},
			wantStatus: http.StatusNoContent,
		},
		{
			name:       "missing cookies stay zero",
			want:       bindCookieParams{},
			wantStatus: http.StatusNoContent,
		},
		{
			name: "repeated scalar keeps first cookie",
			cookies: []*http.Cookie{
				{Name: "session", Value: "first"},
				{Name: "session", Value: "second"},
			},
			want: bindCookieParams{
				Session: "first",
			},
			wantStatus: http.StatusNoContent,
		},
		{
			name: "single cookie fills slice",
			cookies: []*http.Cookie{
				{Name: "role", Value: "only"},
			},
			want: bindCookieParams{
				Roles: []string{"only"},
			},
			wantStatus: http.StatusNoContent,
		},
		{
			name: "generic BindCookie",
			cookies: []*http.Cookie{
				{Name: "session", Value: "generic"},
				{Name: "role", Value: "user"},
				{Name: "role", Value: "admin"},
				{Name: "remember", Value: "false"},
			},
			generic: true,
			want: bindCookieParams{
				Session:  "generic",
				Roles:    []string{"user", "admin"},
				Remember: bindPtr(false),
			},
			wantStatus: http.StatusNoContent,
		},
		{
			name: "invalid boolean rejected",
			cookies: []*http.Cookie{
				{Name: "remember", Value: "maybe"},
			},
			wantStatus:      http.StatusBadRequest,
			wantErrContains: `cookie "remember"`,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var (
				got    bindCookieParams
				gotErr error
			)
			engine := newEngine(testOptions{Routes: func(r *rest.Router) {
				r.Get("/", func(c *rest.Context) error {
					if test.generic {
						got, gotErr = c.Req.BindCookie[bindCookieParams]()
					} else {
						gotErr = c.Req.BindCookieInto(&got)
					}
					if gotErr != nil {
						return gotErr
					}
					return c.NoContent()
				})
			}})

			req := httptest.NewRequest(http.MethodGet, "/", nil)
			for _, cookie := range test.cookies {
				req.AddCookie(cookie)
			}
			resp := pass(t, engine, req)

			assert.Equal(t, test.wantStatus, resp.Code)
			if test.wantStatus == http.StatusNoContent {
				require.NoError(t, gotErr)
				assert.Equal(t, test.want, got)
				return
			}

			require.Error(t, gotErr)
			var restErr rest.Error
			require.ErrorAs(t, gotErr, &restErr)
			assert.Equal(t, test.wantStatus, restErr.Status)
			if test.wantErrContains != "" {
				assert.Contains(t, bindErrText(gotErr), test.wantErrContains)
			}
		})
	}
}

func TestBindPath(t *testing.T) {
	tests := []struct {
		name            string
		route           string
		target          string
		values          map[string]string
		generic         bool
		want            bindPathParams
		wantStatus      int
		wantErrContains string
	}{
		{
			name:   "route parameters",
			route:  "/items/{slug}/{id}/{code}",
			target: "/items/luna/42/7",
			want: bindPathParams{
				ID:   42,
				Slug: "luna",
				Code: bindPtr(uint8(7)),
			},
			wantStatus: http.StatusNoContent,
		},
		{
			name:    "generic BindPath",
			route:   "/items/{slug}/{id}/{code}",
			target:  "/items/luna/42/7",
			generic: true,
			want: bindPathParams{
				ID:   42,
				Slug: "luna",
				Code: bindPtr(uint8(7)),
			},
			wantStatus: http.StatusNoContent,
		},
		{
			name:   "query does not override path",
			route:  "/items/{slug}/{id}",
			target: "/items/luna/42?id=99&slug=query",
			want: bindPathParams{
				ID:   42,
				Slug: "luna",
			},
			wantStatus: http.StatusNoContent,
		},
		{
			name:       "missing path parameters stay zero",
			route:      "/plain",
			target:     "/plain",
			want:       bindPathParams{},
			wantStatus: http.StatusNoContent,
		},
		{
			name:   "empty parameter values are skipped",
			route:  "/",
			target: "/",
			values: map[string]string{
				"id":    "",
				"slug":  "luna",
				"code":  "",
				"Skip":  "x",
				"Plain": "y",
			},
			want: bindPathParams{
				Slug: "luna",
			},
			wantStatus: http.StatusNoContent,
		},
		{
			name:       "skip and untagged fields ignored",
			route:      "/",
			target:     "/",
			values:     map[string]string{"id": "7", "skip": "x", "Plain": "plain"},
			want:       bindPathParams{ID: 7},
			wantStatus: http.StatusNoContent,
		},
		{
			name:            "invalid integer rejected",
			route:           "/items/{slug}/{id}",
			target:          "/items/luna/abc",
			wantStatus:      http.StatusBadRequest,
			wantErrContains: `path "id"`,
		},
		{
			name:            "uint8 overflow rejected",
			route:           "/items/{slug}/{id}/{code}",
			target:          "/items/luna/42/256",
			wantStatus:      http.StatusBadRequest,
			wantErrContains: `path "code"`,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var (
				got    bindPathParams
				gotErr error
			)
			engine := newEngine(testOptions{Routes: func(r *rest.Router) {
				r.Get(test.route, func(c *rest.Context) error {
					if test.generic {
						got, gotErr = c.Req.BindPath[bindPathParams]()
					} else {
						gotErr = c.Req.BindPathInto(&got)
					}
					if gotErr != nil {
						return gotErr
					}
					return c.NoContent()
				})
			}})

			req := httptest.NewRequest(http.MethodGet, test.target, nil)
			for name, value := range test.values {
				req.SetPathValue(name, value)
			}
			resp := pass(t, engine, req)

			assert.Equal(t, test.wantStatus, resp.Code)
			if test.wantStatus == http.StatusNoContent {
				require.NoError(t, gotErr)
				assert.Equal(t, test.want, got)
				return
			}

			require.Error(t, gotErr)
			var restErr rest.Error
			require.ErrorAs(t, gotErr, &restErr)
			assert.Equal(t, test.wantStatus, restErr.Status)
			if test.wantErrContains != "" {
				assert.Contains(t, bindErrText(gotErr), test.wantErrContains)
			}
		})
	}
}

func TestBindForm(t *testing.T) {
	multipartType, multipartBody := bindMultipart(t, func(w *multipart.Writer) {
		require.NoError(t, w.WriteField("name", "luna"))
		require.NoError(t, w.WriteField("age", "3"))
		require.NoError(t, w.WriteField("tag", "a"))
		require.NoError(t, w.WriteField("tag", "b"))
		require.NoError(t, w.WriteField("limit", "9"))
		require.NoError(t, w.WriteField("skip", "x"))
		require.NoError(t, w.WriteField("plain", "y"))
	})

	const (
		callForm        = "BindFormInto"
		callFormGeneric = "BindForm"
		callBindInto    = "BindInto"
		callBindGeneric = "Bind"
	)

	full := bindFormParams{
		Name:  "luna",
		Age:   3,
		Tags:  []string{"a", "b"},
		Limit: bindPtr(9),
	}

	tests := []struct {
		name            string
		call            string
		contentType     string
		body            string
		target          string
		initial         bindFormParams
		want            bindFormParams
		wantStatus      int
		wantErrContains string
	}{
		{
			name:        "urlencoded through BindFormInto",
			call:        callForm,
			contentType: "application/x-www-form-urlencoded",
			body:        `name=luna&age=3&tag=a&tag=b&limit=9&skip=x&plain=y`,
			target:      "/form?name=query&age=99",
			want:        full,
			wantStatus:  http.StatusNoContent,
		},
		{
			name:        "urlencoded through BindInto",
			call:        callBindInto,
			contentType: "application/x-www-form-urlencoded",
			body:        `name=luna&age=3&tag=a&tag=b&limit=9&skip=x&plain=y`,
			want:        full,
			wantStatus:  http.StatusNoContent,
		},
		{
			name:        "urlencoded through Bind generic",
			call:        callBindGeneric,
			contentType: "application/x-www-form-urlencoded",
			body:        `name=luna&age=3&tag=a&tag=b&limit=9&skip=x&plain=y`,
			want:        full,
			wantStatus:  http.StatusNoContent,
		},
		{
			name:        "urlencoded through BindForm generic",
			call:        callFormGeneric,
			contentType: "application/x-www-form-urlencoded",
			body:        `name=luna&age=3&tag=a&tag=b&limit=9&skip=x&plain=y`,
			want:        full,
			wantStatus:  http.StatusNoContent,
		},
		{
			name:        "multipart through BindFormInto",
			call:        callForm,
			contentType: multipartType,
			body:        multipartBody,
			target:      "/form?name=query&age=99",
			want:        full,
			wantStatus:  http.StatusNoContent,
		},
		{
			name:        "multipart through BindInto",
			call:        callBindInto,
			contentType: multipartType,
			body:        multipartBody,
			want:        full,
			wantStatus:  http.StatusNoContent,
		},
		{
			name:        "multipart through BindForm generic",
			call:        callFormGeneric,
			contentType: multipartType,
			body:        multipartBody,
			want:        full,
			wantStatus:  http.StatusNoContent,
		},
		{
			name:        "multipart through Bind generic",
			call:        callBindGeneric,
			contentType: multipartType,
			body:        multipartBody,
			want:        full,
			wantStatus:  http.StatusNoContent,
		},
		{
			name:        "missing fields stay zero",
			call:        callForm,
			contentType: "application/x-www-form-urlencoded",
			body:        ``,
			want:        bindFormParams{},
			wantStatus:  http.StatusNoContent,
		},
		{
			name:        "missing fields retain initial values",
			call:        callForm,
			contentType: "application/x-www-form-urlencoded",
			body:        `age=3`,
			initial:     bindFormParams{Name: "keep", Skip: "skip", Plain: "plain"},
			want:        bindFormParams{Name: "keep", Age: 3, Skip: "skip", Plain: "plain"},
			wantStatus:  http.StatusNoContent,
		},
		{
			name:        "query values are ignored",
			call:        callForm,
			contentType: "application/x-www-form-urlencoded",
			body:        `age=3`,
			target:      "/form?name=fromquery&age=99",
			want:        bindFormParams{Age: 3},
			wantStatus:  http.StatusNoContent,
		},
		{
			name:            "invalid form integer rejected",
			call:            callForm,
			contentType:     "application/x-www-form-urlencoded",
			body:            `age=abc`,
			wantStatus:      http.StatusBadRequest,
			wantErrContains: `form "age"`,
		},
		{
			name:        "malformed urlencoded body rejected",
			call:        callForm,
			contentType: "application/x-www-form-urlencoded",
			body:        `name=%zz`,
			wantStatus:  http.StatusBadRequest,
		},
		{
			name:        "malformed multipart body rejected",
			call:        callForm,
			contentType: "multipart/form-data; boundary=missing",
			body:        `not multipart`,
			wantStatus:  http.StatusBadRequest,
		},
		{
			name:       "missing content type rejected",
			call:       callForm,
			wantStatus: http.StatusUnsupportedMediaType,
		},
		{
			name:        "JSON content type rejected by BindFormInto",
			call:        callForm,
			contentType: "application/json",
			body:        `{"name":"luna"}`,
			wantStatus:  http.StatusUnsupportedMediaType,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var (
				got    bindFormParams
				gotErr error
			)
			engine := newEngine(testOptions{Routes: func(r *rest.Router) {
				r.Post("/form", func(c *rest.Context) error {
					got = test.initial
					switch test.call {
					case callForm:
						gotErr = c.Req.BindFormInto(&got)
					case callFormGeneric:
						got, gotErr = c.Req.BindForm[bindFormParams]()
					case callBindInto:
						gotErr = c.Req.BindInto(&got)
					case callBindGeneric:
						got, gotErr = c.Req.Bind[bindFormParams]()
					}
					if gotErr != nil {
						return gotErr
					}
					return c.NoContent()
				})
			}})

			target := test.target
			if target == "" {
				target = "/form"
			}
			req := httptest.NewRequest(http.MethodPost, target, strings.NewReader(test.body))
			if test.contentType != "" {
				req.Header.Set("Content-Type", test.contentType)
			}
			resp := pass(t, engine, req)

			assert.Equal(t, test.wantStatus, resp.Code)
			if test.wantStatus == http.StatusNoContent {
				require.NoError(t, gotErr)
				assert.Equal(t, test.want, got)
				return
			}

			require.Error(t, gotErr)
			var restErr rest.Error
			require.ErrorAs(t, gotErr, &restErr)
			assert.Equal(t, test.wantStatus, restErr.Status)
			if test.wantErrContains != "" {
				assert.Contains(t, bindErrText(gotErr), test.wantErrContains)
			}
		})
	}
}

func TestBindFormOptions(t *testing.T) {
	multipartType, multipartBody := bindMultipart(t, func(w *multipart.Writer) {
		require.NoError(t, w.WriteField("name", "luna"))
		require.NoError(t, w.WriteField("age", "3"))
		for _, name := range []string{"avatar", "cover"} {
			part, err := w.CreateFormFile(name, name+".png")
			require.NoError(t, err)
			_, err = part.Write([]byte("01234567"))
			require.NoError(t, err)
		}
	})

	tests := []struct {
		name        string
		contentType string
		body        string
		options     []rest.FormOptions
		wantStatus  int
		wantErrIs   error
	}{
		{
			name:        "within all limits",
			contentType: multipartType,
			body:        multipartBody,
			options: []rest.FormOptions{{
				MaxFields:      2,
				MaxFiles:       2,
				MaxUploadBytes: 16,
			}},
			wantStatus: http.StatusNoContent,
		},
		{
			name:        "field limit exceeded",
			contentType: "application/x-www-form-urlencoded",
			body:        `name=luna&age=3`,
			options:     []rest.FormOptions{{MaxFields: 1}},
			wantStatus:  http.StatusRequestEntityTooLarge,
			wantErrIs:   rest.ErrTooManyFields,
		},
		{
			name:        "file limit exceeded",
			contentType: multipartType,
			body:        multipartBody,
			options:     []rest.FormOptions{{MaxFiles: 1}},
			wantStatus:  http.StatusRequestEntityTooLarge,
			wantErrIs:   rest.ErrTooManyFiles,
		},
		{
			name:        "upload bytes limit exceeded",
			contentType: multipartType,
			body:        multipartBody,
			options:     []rest.FormOptions{{MaxUploadBytes: 15}},
			wantStatus:  http.StatusRequestEntityTooLarge,
			wantErrIs:   rest.ErrUploadsTooLarge,
		},
		{
			name:        "last form option wins",
			contentType: "application/x-www-form-urlencoded",
			body:        `name=luna&age=3`,
			options: []rest.FormOptions{
				{MaxFields: 10},
				{MaxFields: 1},
			},
			wantStatus: http.StatusRequestEntityTooLarge,
			wantErrIs:  rest.ErrTooManyFields,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var gotErr error
			engine := newEngine(testOptions{Routes: func(r *rest.Router) {
				r.Post("/", func(c *rest.Context) error {
					var got bindFormParams
					gotErr = c.Req.BindFormInto(&got, test.options...)
					if gotErr != nil {
						return gotErr
					}
					return c.NoContent()
				})
			}})

			resp := serve(engine, http.MethodPost, "/", test.contentType, test.body)
			assert.Equal(t, test.wantStatus, resp.Code)
			if test.wantErrIs == nil {
				require.NoError(t, gotErr)
				return
			}
			require.Error(t, gotErr)
			assert.ErrorIs(t, gotErr, test.wantErrIs)
			var restErr rest.Error
			require.ErrorAs(t, gotErr, &restErr)
			assert.Equal(t, test.wantStatus, restErr.Status)
		})
	}
}

func TestBindUploads(t *testing.T) {
	tests := []struct {
		name       string
		call       string
		fields     [][2]string
		files      []bindFile
		want       bindUploadSummary
		wantStatus int
	}{
		{
			name:   "all upload tags",
			call:   "BindFormInto",
			fields: [][2]string{{"title", "Luna"}},
			files: []bindFile{
				{field: "avatar", name: "a.png", content: "png"},
				{field: "gallery", name: "g1.txt", content: "one"},
				{field: "gallery", name: "g2.txt", content: "two"},
				{field: "files", name: "f1.bin", content: "first"},
				{field: "files", name: "f2.bin", content: "second"},
				{field: "attachments", name: "att.txt", content: "att"},
				{field: "wrong", name: "nope.png", content: "wrong"},
				{field: "skipped", name: "s.png", content: "skip"},
				{field: "Plain", name: "p.png", content: "plain"},
			},
			want: bindUploadSummary{
				Title:      "Luna",
				Avatar:     "a.png",
				AvatarBody: "png",
				Gallery:    []string{"g1.txt", "g2.txt"},
				Files:      []string{"f1.bin", "f2.bin"},
				Fallback:   []string{"att.txt"},
			},
			wantStatus: http.StatusOK,
		},
		{
			name: "json tag fallback through BindInto",
			call: "BindInto",
			files: []bindFile{
				{field: "files", name: "f1.bin", content: "first"},
				{field: "attachments", name: "att.txt", content: "att"},
				{field: "other", name: "x.bin", content: "x"},
			},
			want: bindUploadSummary{
				Files:    []string{"f1.bin"},
				Fallback: []string{"att.txt"},
			},
			wantStatus: http.StatusOK,
		},
		{
			name: "form tag takes precedence over json tag",
			call: "BindFormInto",
			files: []bindFile{
				{field: "wrong", name: "nope.png", content: "wrong"},
			},
			want:       bindUploadSummary{},
			wantStatus: http.StatusOK,
		},
		{
			name: "single upload keeps first file",
			call: "BindFormInto",
			files: []bindFile{
				{field: "avatar", name: "first.png", content: "one"},
				{field: "avatar", name: "second.png", content: "two"},
			},
			want: bindUploadSummary{
				Avatar:     "first.png",
				AvatarBody: "one",
			},
			wantStatus: http.StatusOK,
		},
		{
			name: "generic BindForm binds uploads",
			call: "BindForm",
			fields: [][2]string{
				{"title", "Generic"},
			},
			files: []bindFile{
				{field: "avatar", name: "avatar.png", content: "avatar"},
				{field: "gallery", name: "g.png", content: "gallery"},
				{field: "files", name: "f.bin", content: "file"},
			},
			want: bindUploadSummary{
				Title:      "Generic",
				Avatar:     "avatar.png",
				AvatarBody: "avatar",
				Gallery:    []string{"g.png"},
				Files:      []string{"f.bin"},
			},
			wantStatus: http.StatusOK,
		},
		{
			name:   "missing uploads stay nil",
			call:   "BindFormInto",
			fields: [][2]string{{"title", "Luna"}},
			want: bindUploadSummary{
				Title: "Luna",
			},
			wantStatus: http.StatusOK,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			contentType, body := bindMultipart(t, func(w *multipart.Writer) {
				for _, field := range test.fields {
					require.NoError(t, w.WriteField(field[0], field[1]))
				}
				for _, file := range test.files {
					part, err := w.CreateFormFile(file.field, file.name)
					require.NoError(t, err)
					_, err = part.Write([]byte(file.content))
					require.NoError(t, err)
				}
			})

			engine := newEngine(testOptions{Routes: func(r *rest.Router) {
				r.Post("/upload", func(c *rest.Context) error {
					var (
						form bindUploadForm
						err  error
					)
					if test.call == "BindForm" {
						form, err = c.Req.BindForm[bindUploadForm]()
					} else if test.call == "BindInto" {
						err = c.Req.BindInto(&form)
					} else {
						err = c.Req.BindFormInto(&form)
					}
					if err != nil {
						return err
					}

					summary := bindUploadSummary{
						Title:    form.Title,
						Gallery:  bindUploadNames(form.Gallery),
						Files:    bindUploadNames(form.Files),
						Fallback: bindUploadNames(form.Fallback),
						Skipped:  form.Skipped != nil,
						Plain:    form.Plain != nil,
						Ignored:  form.Ignored,
					}
					if form.Avatar != nil {
						summary.Avatar = form.Avatar.Name()
						file, err := form.Avatar.Open()
						if err != nil {
							return err
						}
						data, readErr := io.ReadAll(file)
						closeErr := file.Close()
						if readErr != nil {
							return readErr
						}
						if closeErr != nil {
							return closeErr
						}
						summary.AvatarBody = string(data)
					}
					return c.JSON(summary)
				})
			}})

			resp := serve(engine, http.MethodPost, "/upload", contentType, body)
			require.Equal(t, test.wantStatus, resp.Code, resp.Body.String())

			var got bindUploadSummary
			require.NoError(t, json.Unmarshal(resp.Body.Bytes(), &got))
			assert.Equal(t, test.want, got)
		})
	}
}

func TestBindValidation(t *testing.T) {
	valid := bindValidated{Name: "luna", Email: "luna@example.com"}

	tests := []struct {
		name            string
		contentType     string
		body            string
		decode          func(c *rest.Context) (bindValidated, error)
		want            bindValidated
		wantStatus      int
		wantValidation  bool
		wantFields      []string
		wantErrContains string
	}{
		{
			name:        "Validate generic JSON valid",
			contentType: "application/json",
			body:        `{"name":"luna","email":"luna@example.com"}`,
			decode: func(c *rest.Context) (bindValidated, error) {
				return c.Req.Validate[bindValidated]()
			},
			want:       valid,
			wantStatus: http.StatusNoContent,
		},
		{
			name:        "ValidateInto JSON valid",
			contentType: "application/json",
			body:        `{"name":"luna","email":"luna@example.com"}`,
			decode: func(c *rest.Context) (bindValidated, error) {
				var got bindValidated
				err := c.Req.ValidateInto(&got)
				return got, err
			},
			want:       valid,
			wantStatus: http.StatusNoContent,
		},
		{
			name:        "Validate generic JSON invalid",
			contentType: "application/json",
			body:        `{"email":"bad"}`,
			decode: func(c *rest.Context) (bindValidated, error) {
				return c.Req.Validate[bindValidated]()
			},
			wantStatus:     http.StatusUnprocessableEntity,
			wantValidation: true,
			wantFields:     []string{"name", "email"},
		},
		{
			name:        "ValidateInto JSON invalid email",
			contentType: "application/json",
			body:        `{"name":"luna","email":"not-an-email"}`,
			decode: func(c *rest.Context) (bindValidated, error) {
				var got bindValidated
				err := c.Req.ValidateInto(&got)
				return got, err
			},
			wantStatus:     http.StatusUnprocessableEntity,
			wantValidation: true,
			wantFields:     []string{"email"},
		},
		{
			name:        "ValidateInto JSON missing fields",
			contentType: "application/json",
			body:        `{}`,
			decode: func(c *rest.Context) (bindValidated, error) {
				var got bindValidated
				err := c.Req.ValidateInto(&got)
				return got, err
			},
			wantStatus:     http.StatusUnprocessableEntity,
			wantValidation: true,
			wantFields:     []string{"name", "email"},
		},
		{
			name:        "Validate supports form",
			contentType: "application/x-www-form-urlencoded",
			body:        `name=luna&email=luna@example.com`,
			decode: func(c *rest.Context) (bindValidated, error) {
				var got bindValidated
				err := c.Req.ValidateInto(&got)
				return got, err
			},
			want:       valid,
			wantStatus: http.StatusNoContent,
		},
		{
			name:        "Validate rejects invalid form",
			contentType: "application/x-www-form-urlencoded",
			body:        `name=luna&email=bad`,
			decode: func(c *rest.Context) (bindValidated, error) {
				var got bindValidated
				err := c.Req.ValidateInto(&got)
				return got, err
			},
			wantStatus:     http.StatusUnprocessableEntity,
			wantValidation: true,
			wantFields:     []string{"email"},
		},
		{
			name:        "Validate supports XML",
			contentType: "application/xml",
			body:        `<bindValidated><name>luna</name><email>luna@example.com</email></bindValidated>`,
			decode: func(c *rest.Context) (bindValidated, error) {
				var got bindValidated
				err := c.Req.ValidateInto(&got)
				return got, err
			},
			want:       valid,
			wantStatus: http.StatusNoContent,
		},
		{
			name:        "Validate rejects invalid XML",
			contentType: "application/xml",
			body:        `<bindValidated><name>luna</name><email>bad</email></bindValidated>`,
			decode: func(c *rest.Context) (bindValidated, error) {
				var got bindValidated
				err := c.Req.ValidateInto(&got)
				return got, err
			},
			wantStatus:     http.StatusUnprocessableEntity,
			wantValidation: true,
			wantFields:     []string{"email"},
		},
		{
			name:        "Validate ignores unknown JSON field by default",
			contentType: "application/json",
			body:        `{"name":"luna","email":"luna@example.com","extra":true}`,
			decode: func(c *rest.Context) (bindValidated, error) {
				return c.Req.Validate[bindValidated]()
			},
			want:       valid,
			wantStatus: http.StatusNoContent,
		},
		{
			name:        "Validate strict unknown JSON field fails binding",
			contentType: "application/json",
			body:        `{"name":"luna","email":"luna@example.com","extra":true}`,
			decode: func(c *rest.Context) (bindValidated, error) {
				return c.Req.Validate[bindValidated](rest.DecodeOptions{DisallowUnknownJSONFields: true})
			},
			wantStatus:      http.StatusBadRequest,
			wantErrContains: `json: unknown field "extra"`,
		},
		{
			name:        "ValidateInto strict unknown JSON field fails binding",
			contentType: "application/json",
			body:        `{"name":"luna","email":"luna@example.com","extra":true}`,
			decode: func(c *rest.Context) (bindValidated, error) {
				var got bindValidated
				err := c.Req.ValidateInto(&got, rest.DecodeOptions{DisallowUnknownJSONFields: true})
				return got, err
			},
			wantStatus:      http.StatusBadRequest,
			wantErrContains: `json: unknown field "extra"`,
		},
		{
			name:        "Validate rejects malformed JSON",
			contentType: "application/json",
			body:        `{"name":`,
			decode: func(c *rest.Context) (bindValidated, error) {
				var got bindValidated
				err := c.Req.ValidateInto(&got)
				return got, err
			},
			wantStatus:      http.StatusBadRequest,
			wantErrContains: "unexpected EOF",
		},
		{
			name:        "Validate rejects unsupported media type",
			contentType: "text/plain",
			body:        `luna`,
			decode: func(c *rest.Context) (bindValidated, error) {
				var got bindValidated
				err := c.Req.ValidateInto(&got)
				return got, err
			},
			wantStatus: http.StatusUnsupportedMediaType,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var (
				got    bindValidated
				gotErr error
			)
			engine := newEngine(testOptions{Routes: func(r *rest.Router) {
				r.Post("/", func(c *rest.Context) error {
					got, gotErr = test.decode(c)
					if gotErr != nil {
						return gotErr
					}
					return c.NoContent()
				})
			}})

			resp := serve(engine, http.MethodPost, "/", test.contentType, test.body)
			assert.Equal(t, test.wantStatus, resp.Code, resp.Body.String())
			switch {
			case test.wantValidation:
				require.Error(t, gotErr)
				var failures validation.Errors
				require.ErrorAs(t, gotErr, &failures)
				assert.True(t, failures.Any())
				assert.Len(t, failures, len(test.wantFields))
				for _, field := range test.wantFields {
					assert.NotEmpty(t, failures.Messages(field))
				}
				var restErr rest.Error
				assert.False(t, errors.As(gotErr, &restErr))
				assert.Contains(t, resp.Body.String(), "The given data was invalid.")
			case test.wantStatus == http.StatusNoContent:
				require.NoError(t, gotErr)
				assert.Equal(t, test.want, got)
			default:
				require.Error(t, gotErr)
				if test.wantErrContains != "" {
					assert.Contains(t, bindErrText(gotErr), test.wantErrContains)
				}
			}
		})
	}
}

func TestBindValueKinds(t *testing.T) {
	at := time.Date(2026, 12, 25, 15, 58, 8, 0, time.UTC)
	next := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	ptr, double := 7, 9
	doublePtr := &double

	values := url.Values{
		"int":     {"-1"},
		"int8":    {"-128"},
		"int16":   {"-300"},
		"int32":   {"-70000"},
		"int64":   {"-5000000000"},
		"uint":    {"1"},
		"uint8":   {"255"},
		"uint16":  {"65535"},
		"uint32":  {"4000000000"},
		"uint64":  {"18000000000000000000"},
		"float32": {"1.5"},
		"float64": {"-2.25"},
		"bool":    {"true"},
		"label":   {"luna"},
		"at":      {"2026-12-25T15:58:08Z"},
		"ip":      {"192.0.2.1"},
		"ptr":     {"7"},
		"double":  {"9"},
		"slice":   {"3", "1", "2"},
		"times":   {"2026-12-25T15:58:08Z", "2027-01-01T00:00:00Z"},
	}

	want := bindNumbers{
		Int:     -1,
		Int8:    -128,
		Int16:   -300,
		Int32:   -70000,
		Int64:   -5000000000,
		Uint:    1,
		Uint8:   255,
		Uint16:  65535,
		Uint32:  4000000000,
		Uint64:  18000000000000000000,
		Float32: 1.5,
		Float64: -2.25,
		Bool:    true,
		Label:   "LUNA",
		At:      at,
		IP:      net.ParseIP("192.0.2.1"),
		Ptr:     &ptr,
		Double:  &doublePtr,
		Slice:   []int{3, 1, 2},
		Times:   []time.Time{at, next},
	}

	var (
		got    bindNumbers
		gotErr error
	)
	engine := newEngine(testOptions{Routes: func(r *rest.Router) {
		r.Get("/", func(c *rest.Context) error {
			gotErr = c.Req.BindQueryInto(&got)
			if gotErr != nil {
				return gotErr
			}
			return c.NoContent()
		})
	}})

	req := httptest.NewRequest(http.MethodGet, "/?"+values.Encode(), nil)
	resp := pass(t, engine, req)
	require.NoError(t, gotErr)
	assert.Equal(t, http.StatusNoContent, resp.Code)
	assert.Equal(t, want, got)
}

func TestBindValueErrors(t *testing.T) {
	tests := []struct {
		name            string
		target          string
		want            bindValue
		wantStatus      int
		wantErrContains string
	}{
		{
			name:            "int8 overflow rejected",
			target:          "/?int8=128",
			want:            bindValue{},
			wantStatus:      http.StatusBadRequest,
			wantErrContains: `query "int8"`,
		},
		{
			name:       "int8 minimum accepted",
			target:     "/?int8=-128",
			want:       bindValue{Int8: -128},
			wantStatus: http.StatusNoContent,
		},
		{
			name:            "uint8 overflow rejected",
			target:          "/?uint8=256",
			want:            bindValue{},
			wantStatus:      http.StatusBadRequest,
			wantErrContains: `query "uint8"`,
		},
		{
			name:            "negative uint rejected",
			target:          "/?uint=-1",
			want:            bindValue{},
			wantStatus:      http.StatusBadRequest,
			wantErrContains: `query "uint"`,
		},
		{
			name:            "float32 overflow rejected",
			target:          "/?float32=1e40",
			want:            bindValue{},
			wantStatus:      http.StatusBadRequest,
			wantErrContains: `query "float32"`,
		},
		{
			name:            "float64 overflow rejected",
			target:          "/?float64=1e309",
			want:            bindValue{},
			wantStatus:      http.StatusBadRequest,
			wantErrContains: `query "float64"`,
		},
		{
			name:            "NaN rejected",
			target:          "/?float64=NaN",
			want:            bindValue{},
			wantStatus:      http.StatusBadRequest,
			wantErrContains: "non-finite number",
		},
		{
			name:            "positive infinity rejected",
			target:          "/?float64=%2BInf",
			want:            bindValue{},
			wantStatus:      http.StatusBadRequest,
			wantErrContains: "non-finite number",
		},
		{
			name:            "negative infinity rejected",
			target:          "/?float64=-Inf",
			want:            bindValue{},
			wantStatus:      http.StatusBadRequest,
			wantErrContains: "non-finite number",
		},
		{
			name:            "text unmarshaler error rejected",
			target:          "/?label=bad",
			want:            bindValue{},
			wantStatus:      http.StatusBadRequest,
			wantErrContains: "invalid label",
		},
		{
			name:            "pointer remains nil on conversion error",
			target:          "/?ptr=abc",
			want:            bindValue{},
			wantStatus:      http.StatusBadRequest,
			wantErrContains: `query "ptr"`,
		},
		{
			name:       "pointer allocated on success",
			target:     "/?ptr=7",
			want:       bindValue{Ptr: bindPtr(7)},
			wantStatus: http.StatusNoContent,
		},
		{
			name:       "pointer slice fills every element",
			target:     "/?ints=1&ints=2",
			want:       bindValue{Ints: bindSlicePtr(1, 2)},
			wantStatus: http.StatusNoContent,
		},
		{
			name:       "text unmarshaler transforms value",
			target:     "/?label=luna",
			want:       bindValue{Label: "LUNA"},
			wantStatus: http.StatusNoContent,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var (
				got    bindValue
				gotErr error
			)
			engine := newEngine(testOptions{Routes: func(r *rest.Router) {
				r.Get("/", func(c *rest.Context) error {
					gotErr = c.Req.BindQueryInto(&got)
					if gotErr != nil {
						return gotErr
					}
					return c.NoContent()
				})
			}})

			req := httptest.NewRequest(http.MethodGet, test.target, nil)
			resp := pass(t, engine, req)
			assert.Equal(t, test.want, got)
			assert.Equal(t, test.wantStatus, resp.Code)

			if test.wantStatus == http.StatusNoContent {
				require.NoError(t, gotErr)
				return
			}
			require.Error(t, gotErr)
			var restErr rest.Error
			require.ErrorAs(t, gotErr, &restErr)
			assert.Equal(t, test.wantStatus, restErr.Status)
			if test.wantErrContains != "" {
				assert.Contains(t, bindErrText(gotErr), test.wantErrContains)
			}
		})
	}
}

func TestBindUnsupportedFieldTypePanics(t *testing.T) {
	engine := newEngine(testOptions{Routes: func(r *rest.Router) {
		r.Get("/", func(c *rest.Context) error {
			var got struct {
				Values map[string]string `query:"values"`
			}
			if err := c.Req.BindQueryInto(&got); err != nil {
				return err
			}
			return c.NoContent()
		})
	}})

	assert.NotPanics(t, func() {
		resp := pass(t, engine, httptest.NewRequest(http.MethodGet, "/", nil))
		assert.Equal(t, http.StatusNoContent, resp.Code)
	})
	require.PanicsWithValue(t, "rest: unsupported binding field type map[string]string", func() {
		pass(t, engine, httptest.NewRequest(http.MethodGet, "/?values=a", nil))
	})
}

func TestBindErrorClassification(t *testing.T) {
	tests := []struct {
		name          string
		readErr       error
		wantStatus    int
		wantRestError bool
	}{
		{
			name:          "plain reader failure becomes bad request",
			readErr:       errors.New("source failed"),
			wantStatus:    http.StatusBadRequest,
			wantRestError: true,
		},
		{
			name:          "timeout reader failure becomes request timeout",
			readErr:       bindTimeoutError{},
			wantStatus:    http.StatusRequestTimeout,
			wantRestError: true,
		},
		{
			name:          "network reader failure stays internal error",
			readErr:       bindNetworkError{},
			wantStatus:    http.StatusInternalServerError,
			wantRestError: false,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var gotErr error
			engine := newEngine(testOptions{Routes: func(r *rest.Router) {
				r.Post("/", func(c *rest.Context) error {
					var got bindUser
					gotErr = c.Req.BindJSONInto(&got)
					if gotErr != nil {
						return gotErr
					}
					return c.NoContent()
				})
			}})

			req := httptest.NewRequest(http.MethodPost, "/", bindReader{err: test.readErr})
			req.Header.Set("Content-Type", "application/json")
			resp := pass(t, engine, req)

			require.Error(t, gotErr)
			assert.Equal(t, test.wantStatus, resp.Code)
			var restErr rest.Error
			if test.wantRestError {
				require.ErrorAs(t, gotErr, &restErr)
				assert.Equal(t, test.wantStatus, restErr.Status)
				assert.ErrorIs(t, gotErr, test.readErr)
				return
			}
			assert.False(t, errors.As(gotErr, &restErr))
			assert.ErrorIs(t, gotErr, test.readErr)
		})
	}

	t.Run("body limit failure becomes request entity too large", func(t *testing.T) {
		var gotErr error
		engine := newEngine(testOptions{Routes: func(r *rest.Router) {
			r.Post("/", func(c *rest.Context) error {
				var got bindUser
				gotErr = c.Req.BindJSONInto(&got)
				if gotErr != nil {
					return gotErr
				}
				return c.NoContent()
			})
		}})

		req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"name":"luna"}`))
		req.Header.Set("Content-Type", "application/json")
		req.Body = http.MaxBytesReader(httptest.NewRecorder(), req.Body, 4)
		resp := pass(t, engine, req)

		require.Error(t, gotErr)
		assert.Equal(t, http.StatusRequestEntityTooLarge, resp.Code)
		var restErr rest.Error
		require.ErrorAs(t, gotErr, &restErr)
		assert.Equal(t, http.StatusRequestEntityTooLarge, restErr.Status)
		var maxBytes *http.MaxBytesError
		assert.ErrorAs(t, gotErr, &maxBytes)
		assert.Contains(t, bindErrText(gotErr), "request body too large")
	})

	t.Run("JSON invalid destination error is preserved", func(t *testing.T) {
		tests := []struct {
			name string
			bind func(c *rest.Context) error
		}{
			{
				name: "nil destination",
				bind: func(c *rest.Context) error {
					return c.Req.BindJSONInto(nil)
				},
			},
			{
				name: "non-pointer destination",
				bind: func(c *rest.Context) error {
					var dst bindUser
					return c.Req.BindJSONInto(dst)
				},
			},
		}

		for _, test := range tests {
			t.Run(test.name, func(t *testing.T) {
				var gotErr error
				engine := newEngine(testOptions{Routes: func(r *rest.Router) {
					r.Post("/", func(c *rest.Context) error {
						gotErr = test.bind(c)
						return c.NoContent()
					})
				}})

				resp := serve(engine, http.MethodPost, "/", "application/json", `{"name":"luna"}`)
				require.Equal(t, http.StatusNoContent, resp.Code)
				require.Error(t, gotErr)

				var invalid *json.InvalidUnmarshalError
				require.ErrorAs(t, gotErr, &invalid)
				var restErr rest.Error
				assert.False(t, errors.As(gotErr, &restErr))
			})
		}
	})
}
