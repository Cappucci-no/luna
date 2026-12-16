package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestUserErrorsUseApplicationMapping(t *testing.T) {
	app := newApp()

	serve := func(method, path, body string) (int, string) {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		recorder := httptest.NewRecorder()
		app.ServeHTTP(recorder, req)
		response := recorder.Result()
		defer response.Body.Close()
		data, err := io.ReadAll(response.Body)
		if err != nil {
			t.Fatal(err)
		}

		return response.StatusCode, string(data)
	}

	if status, body := serve(http.MethodGet, "/users/missing", ""); status != http.StatusNotFound || body != `{"message":"Not Found"}` {
		t.Fatalf("missing user: %d %s", status, body)
	}

	input := `{"name":"Ada","email":"ada@example.com","password":"Password1","birthday":"1990-01-01","terms":true}`
	if status, body := serve(http.MethodPost, "/users", input); status != http.StatusCreated {
		t.Fatalf("create user: %d %s", status, body)
	}
	if status, body := serve(http.MethodPost, "/users", input); status != http.StatusConflict || body != `{"message":"Conflict"}` {
		t.Fatalf("duplicate user: %d %s", status, body)
	}
}
