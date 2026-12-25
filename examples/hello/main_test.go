package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Cappucci-no/luna"
)

const validUser = `{"name":"Ada","email":"ada@example.com","password":"Password1","birthday":"1990-01-01","terms":true}`

func TestUserErrorsUseApplicationMapping(t *testing.T) {
	tests := []struct {
		name       string
		method     string
		target     string
		body       string
		seed       bool
		wantStatus int
		wantBody   string
	}{
		{
			name: "missing user", method: http.MethodGet, target: "/users/missing",
			wantStatus: http.StatusNotFound, wantBody: `{"message":"Not Found"}`,
		},
		{
			name: "create user", method: http.MethodPost, target: "/users", body: validUser,
			wantStatus: http.StatusCreated,
		},
		{
			name: "duplicate user", method: http.MethodPost, target: "/users", body: validUser, seed: true,
			wantStatus: http.StatusConflict, wantBody: `{"message":"Conflict"}`,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			app := newTestApp()
			if test.seed {
				resp := serve(app, http.MethodPost, "/users", validUser)
				require.Equal(t, http.StatusCreated, resp.Code)
			}
			resp := serve(app, test.method, test.target, test.body)

			assert.Equal(t, test.wantStatus, resp.Code)
			if test.wantBody != "" {
				assert.Equal(t, test.wantBody, resp.Body.String())
			}
		})
	}
}

func TestConcurrentUserCreation(t *testing.T) {
	app := newTestApp()
	const n = 16
	results := make(chan int, n)
	for range n {
		go func() {
			results <- serve(app, http.MethodPost, "/users", validUser).Code
		}()
	}
	counts := map[int]int{}
	for range n {
		counts[<-results]++
	}
	want := map[int]int{http.StatusCreated: 1, http.StatusConflict: n - 1}
	assert.Equal(t, want, counts)
}

func TestUserBindingAndValidation(t *testing.T) {
	tests := []struct {
		name       string
		body       string
		wantStatus int
	}{
		{"malformed JSON", `{"name":`, http.StatusBadRequest},
		{"missing required fields", `{"name":"Ada"}`, http.StatusUnprocessableEntity},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			app := newTestApp()
			resp := serve(app, http.MethodPost, "/users", test.body)
			assert.Equal(t, test.wantStatus, resp.Code)
			assert.Empty(t, resp.Header().Get("X-Created"))

			resp = serve(app, http.MethodGet, "/users/1", "")
			assert.Equal(t, http.StatusNotFound, resp.Code)
		})
	}
}

func TestOptionsIsolateApplicationStores(t *testing.T) {
	first, second := newTestApp(), newTestApp()
	resp := serve(first, http.MethodPost, "/users", validUser)
	require.Equal(t, http.StatusCreated, resp.Code)

	tests := []struct {
		name       string
		app        *luna.App
		wantStatus int
	}{
		{"first store", first, http.StatusOK},
		{"second store", second, http.StatusNotFound},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			resp := serve(test.app, http.MethodGet, "/users/1", "")
			assert.Equal(t, test.wantStatus, resp.Code)
		})
	}
}

func newTestApp() *luna.App {
	opts := options()
	opts.Configure = nil
	return luna.New(opts)
}

func serve(app *luna.App, method, target, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	resp := httptest.NewRecorder()
	app.ServeHTTP(resp, req)
	return resp
}
