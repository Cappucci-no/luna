package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Cappucci-no/luna"
)

func TestUserErrorsUseApplicationMapping(t *testing.T) {
	opts := options()
	opts.Configure = nil
	app := luna.New(opts)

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

func TestConcurrentUserCreation(t *testing.T) {
	opts := options()
	opts.Configure = nil
	app := luna.New(opts)
	const input = `{"name":"Ada","email":"ada@example.com","password":"Password1","birthday":"1990-01-01","terms":true}`
	const n = 16
	results := make(chan int, n)
	for range n {
		go func() {
			req := httptest.NewRequest(http.MethodPost, "/users", strings.NewReader(input))
			req.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			app.ServeHTTP(w, req)
			results <- w.Code
		}()
	}
	counts := map[int]int{}
	for range n {
		counts[<-results]++
	}
	if counts[http.StatusCreated] != 1 || counts[http.StatusConflict] != n-1 {
		t.Fatal(counts)
	}
}

func TestUserBindingAndValidation(t *testing.T) {
	opts := options()
	opts.Configure = nil
	app := luna.New(opts)
	for _, tc := range []struct {
		body   string
		status int
	}{
		{`{"name":`, http.StatusBadRequest},
		{`{"name":"Ada"}`, http.StatusUnprocessableEntity},
	} {
		req := httptest.NewRequest(http.MethodPost, "/users", strings.NewReader(tc.body))
		req.Header.Set("Content-Type", "application/json")
		response := httptest.NewRecorder()
		app.ServeHTTP(response, req)

		if response.Code != tc.status || response.Header().Get("X-Created") != "" {
			t.Fatalf("POST /users: got %d %s, want %d without creation header", response.Code, response.Body, tc.status)
		}
	}

	response := httptest.NewRecorder()
	app.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/users/1", nil))
	if response.Code != http.StatusNotFound {
		t.Fatalf("invalid input created a user: %d %s", response.Code, response.Body)
	}
}

func TestOptionsIsolateApplicationStores(t *testing.T) {
	opts := options()
	opts.Configure = nil
	first, second := luna.New(opts), luna.New(opts)
	input := `{"name":"Ada","email":"ada@example.com","password":"Password1","birthday":"1990-01-01","terms":true}`
	req := httptest.NewRequest(http.MethodPost, "/users", strings.NewReader(input))
	req.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	first.ServeHTTP(response, req)
	if response.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", response.Code, response.Body)
	}

	for app, want := range map[*luna.App]int{first: http.StatusOK, second: http.StatusNotFound} {
		response := httptest.NewRecorder()
		app.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/users/1", nil))
		if response.Code != want {
			t.Fatalf("GET /users/1 returned %d, want %d", response.Code, want)
		}
	}
}
