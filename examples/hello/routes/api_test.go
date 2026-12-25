package routes

import (
	"bytes"
	"encoding/base64"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Cappucci-no/luna/examples/hello/user"
	"github.com/Cappucci-no/luna/rest"
	"github.com/Cappucci-no/luna/rest/middleware"
)

const validUser = `{"name":"Ada","email":"ada@example.com","password":"Password1","birthday":"1990-01-01","terms":true}`

func TestRegister(t *testing.T) {
	avatarType, avatarBody := avatarRequest(t, "Portrait")
	untitledType, untitledBody := avatarRequest(t, "")
	tests := []struct {
		name        string
		method      string
		target      string
		contentType string
		body        []byte
		seed        bool
		wantStatus  int
		wantBody    string
		wantCreated string
	}{
		{
			name: "health", method: http.MethodGet, target: "/health",
			wantStatus: http.StatusOK, wantBody: "ok",
		},
		{
			name: "search", method: http.MethodGet, target: "/search?page=3",
			wantStatus: http.StatusOK, wantBody: `{"page":3}`,
		},
		{
			name: "invalid search", method: http.MethodGet, target: "/search?page=three",
			wantStatus: http.StatusBadRequest,
		},
		{
			name: "create user", method: http.MethodPost, target: "/users",
			contentType: "application/json", body: []byte(validUser),
			wantStatus: http.StatusCreated,
			wantBody:   `{"id":"1","name":"Ada","email":"ada@example.com"}`, wantCreated: "true",
		},
		{
			name: "duplicate email", method: http.MethodPost, target: "/users", seed: true,
			contentType: "application/json", body: []byte(validUser),
			wantStatus: http.StatusConflict, wantBody: `{"message":"Conflict"}`,
		},
		{
			name: "malformed JSON", method: http.MethodPost, target: "/users",
			contentType: "application/json", body: []byte(`{"name":`),
			wantStatus: http.StatusBadRequest,
		},
		{
			name: "missing required field", method: http.MethodPost, target: "/users",
			contentType: "application/json", body: []byte(`{"name":"Ada"}`),
			wantStatus: http.StatusUnprocessableEntity,
		},
		{
			name: "find user", method: http.MethodGet, target: "/users/1", seed: true,
			wantStatus: http.StatusOK, wantBody: `{"id":"1","name":"Ada","email":"ada@example.com"}`,
		},
		{
			name: "missing user", method: http.MethodGet, target: "/users/missing",
			wantStatus: http.StatusNotFound, wantBody: `{"message":"Not Found"}`,
		},
		{
			name: "upload avatar", method: http.MethodPost, target: "/avatar",
			contentType: avatarType, body: avatarBody,
			wantStatus: http.StatusOK,
			wantBody:   `{"contentType":"image/png","filename":"avatar.png","size":68,"title":"Portrait"}`,
		},
		{
			name: "avatar requires title", method: http.MethodPost, target: "/avatar",
			contentType: untitledType, body: untitledBody,
			wantStatus: http.StatusUnprocessableEntity,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			store := new(user.Store)
			if test.seed {
				_, err := store.Create("Ada", "ada@example.com")
				require.NoError(t, err)
			}
			engine := rest.New(rest.Options{Middleware: []rest.Middleware{
				middleware.Errors(func(e *rest.Errors) {
					e.Map(user.ErrNotFound, http.StatusNotFound)
					e.Map(user.ErrDuplicate, http.StatusConflict)
				}),
			}})
			Register(engine.Router, store)
			req := httptest.NewRequest(test.method, test.target, bytes.NewReader(test.body))
			if test.contentType != "" {
				req.Header.Set("Content-Type", test.contentType)
			}
			resp := httptest.NewRecorder()

			engine.ServeHTTP(resp, req)

			assert.Equal(t, test.wantStatus, resp.Code)
			if test.wantBody != "" {
				assert.Equal(t, test.wantBody, resp.Body.String())
			}
			assert.Equal(t, test.wantCreated, resp.Header().Get("X-Created"))
		})
	}
}

func TestRegisterVersions(t *testing.T) {
	engine := rest.New()
	Register(engine.Router, new(user.Store))
	req := httptest.NewRequest(http.MethodGet, "/v1/one", nil)
	resp := httptest.NewRecorder()

	engine.ServeHTTP(resp, req)

	assert.Equal(t, http.StatusOK, resp.Code)
	assert.Equal(t, "one", resp.Body.String())
}

func avatarRequest(t *testing.T, title string) (string, []byte) {
	t.Helper()
	png, err := base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII=")
	require.NoError(t, err)
	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)
	require.NoError(t, writer.WriteField("title", title))
	part, err := writer.CreateFormFile("avatar", "avatar.png")
	require.NoError(t, err)
	_, err = part.Write(png)
	require.NoError(t, err)
	require.NoError(t, writer.Close())
	return writer.FormDataContentType(), body.Bytes()
}
