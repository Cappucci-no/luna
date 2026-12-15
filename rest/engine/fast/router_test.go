package fast

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/valyala/fasthttp"

	"github.com/Cappucci-no/luna/rest"
)

func textHandler(text string) rest.Handler {
	return func(c *rest.Context) error { return c.Text(text) }
}

func dashHandler(c *rest.Context) error {
	return c.Text(c.Req.Param("a") + "-" + c.Req.Param("b"))
}

func dispatchHost(t *testing.T, mux *rest.Mux, method, host, target string) reply {
	t.Helper()

	engine := mustNewEngine(t)
	mux.Handle(engine)

	request := fasthttp.AcquireRequest()
	defer fasthttp.ReleaseRequest(request)
	request.Header.SetMethod(method)
	request.SetRequestURI(target)
	if host != "" {
		request.Header.SetHost(host)
	}

	var ctx fasthttp.RequestCtx
	ctx.Init(request, nil, nil)
	engine.dispatch(&ctx)

	header := make(http.Header)
	ctx.Response.Header.VisitAll(func(key, value []byte) {
		header.Add(string(key), string(value))
	})

	return reply{status: ctx.Response.StatusCode(), body: string(ctx.Response.Body()), header: header}
}

func TestNativePatternSyntax(t *testing.T) {
	t.Run("root exact", func(t *testing.T) {
		mux := newMux(nil)
		mux.Get("/{$}", textHandler("root"))

		if got := dispatch(t, mux, "GET", "/", "", nil); got.status != 200 || got.body != "root" {
			t.Fatalf("root: %d %q", got.status, got.body)
		}
		if got := dispatch(t, mux, "GET", "/elsewhere", "", nil); got.status != 404 {
			t.Fatalf("elsewhere: %d %q", got.status, got.body)
		}
	})

	t.Run("subtree", func(t *testing.T) {
		mux := newMux(nil)
		mux.Get("/docs/", textHandler("docs"))

		for _, path := range []string{"/docs/", "/docs/guide", "/docs/a/b"} {
			if got := dispatch(t, mux, "GET", path, "", nil); got.status != 200 || got.body != "docs" {
				t.Fatalf("%s: %d %q", path, got.status, got.body)
			}
		}
		got := dispatch(t, mux, "GET", "/docs?q=1", "", nil)
		if got.status != 307 || got.header.Get("Location") != "/docs/?q=1" {
			t.Fatalf("redirect: %d loc=%q", got.status, got.header.Get("Location"))
		}
	})

	t.Run("single wildcard", func(t *testing.T) {
		mux := newMux(nil)
		mux.Get("/users/{id}", func(c *rest.Context) error { return c.Text(c.Req.Param("id")) })

		if got := dispatch(t, mux, "GET", "/users/7", "", nil); got.status != 200 || got.body != "7" {
			t.Fatalf("match: %d %q", got.status, got.body)
		}
		for _, path := range []string{"/users/", "/users/7/posts", "/users"} {
			if got := dispatch(t, mux, "GET", path, "", nil); got.status != 404 {
				// /users is redirected to /users/ by ServeMux only when a
				// trailing-slash pattern exists; here it must be a 404.
				t.Fatalf("%s: %d %q", path, got.status, got.body)
			}
		}
	})

	t.Run("multi wildcard", func(t *testing.T) {
		mux := newMux(nil)
		mux.Get("/files/{path...}", func(c *rest.Context) error { return c.Text("[" + c.Req.Param("path") + "]") })

		for _, test := range []struct{ path, body string }{
			{"/files/", "[]"},
			{"/files/a", "[a]"},
			{"/files/a/b/c", "[a/b/c]"},
		} {
			if got := dispatch(t, mux, "GET", test.path, "", nil); got.status != 200 || got.body != test.body {
				t.Fatalf("%s: %d %q", test.path, got.status, got.body)
			}
		}
		got := dispatch(t, mux, "GET", "/files", "", nil)
		if got.status != 307 || got.header.Get("Location") != "/files/" {
			t.Fatalf("redirect: %d loc=%q", got.status, got.header.Get("Location"))
		}
	})

	t.Run("end marker", func(t *testing.T) {
		mux := newMux(nil)
		mux.Get("/docs/{$}", textHandler("docs"))

		if got := dispatch(t, mux, "GET", "/docs/", "", nil); got.status != 200 || got.body != "docs" {
			t.Fatalf("exact: %d %q", got.status, got.body)
		}
		if got := dispatch(t, mux, "GET", "/docs/child", "", nil); got.status != 404 {
			t.Fatalf("child: %d %q", got.status, got.body)
		}
		if got := dispatch(t, mux, "GET", "/docs", "", nil); got.status != 307 || got.header.Get("Location") != "/docs/" {
			t.Fatalf("redirect: %d loc=%q", got.status, got.header.Get("Location"))
		}
	})

	t.Run("GET matches HEAD", func(t *testing.T) {
		mux := newMux(nil)
		mux.Get("/things/{id}", func(c *rest.Context) error { return c.Text(c.Req.Param("id")) })

		got := dispatch(t, mux, "HEAD", "/things/3", "", nil)
		if got.status != 200 {
			t.Fatalf("HEAD: %d %q", got.status, got.body)
		}
		got = dispatch(t, mux, "POST", "/things/3", "", nil)
		if got.status != 405 || got.header.Get("Allow") != "GET, HEAD" {
			t.Fatalf("POST: %d allow=%q", got.status, got.header.Get("Allow"))
		}
	})
}

func TestRoutePrecedenceAndBacktracking(t *testing.T) {
	mux := newMux(nil)
	mux.Get("/a/b/z", textHandler("static"))
	mux.Get("/a/{a}/c", func(c *rest.Context) error { return c.Text("param:" + c.Req.Param("a")) })
	mux.Get("/a/{a}", func(c *rest.Context) error { return c.Text("short:" + c.Req.Param("a")) })

	if got := dispatch(t, mux, "GET", "/a/b/c", "", nil); got.status != 200 || got.body != "param:b" {
		t.Fatalf("backtrack: %d %q", got.status, got.body)
	}
	if got := dispatch(t, mux, "GET", "/a/b", "", nil); got.status != 200 || got.body != "short:b" {
		t.Fatalf("shorter param: %d %q", got.status, got.body)
	}
	if got := dispatch(t, mux, "GET", "/a/b/z", "", nil); got.status != 200 || got.body != "static" {
		t.Fatalf("static: %d %q", got.status, got.body)
	}
}

func TestWildcardSpecificity(t *testing.T) {
	mux := newMux(nil)
	mux.Get("/a/{rest...}", func(c *rest.Context) error { return c.Text("multi:" + c.Req.Param("rest")) })
	mux.Get("/a/{a}/{b}", dashHandler)

	if got := dispatch(t, mux, "GET", "/a/x/y", "", nil); got.status != 200 || got.body != "x-y" {
		t.Fatalf("two singles beat multi: %d %q", got.status, got.body)
	}
	if got := dispatch(t, mux, "GET", "/a/x/y/z", "", nil); got.status != 200 || got.body != "multi:x/y/z" {
		t.Fatalf("multi fallback: %d %q", got.status, got.body)
	}
}

func TestStaticAndEndMarkerBeatSubtree(t *testing.T) {
	mux := newMux(nil)
	mux.Get("/a/{$}", textHandler("exact"))
	mux.Get("/a/", textHandler("subtree"))

	if got := dispatch(t, mux, "GET", "/a/", "", nil); got.status != 200 || got.body != "exact" {
		t.Fatalf("exact: %d %q", got.status, got.body)
	}
	if got := dispatch(t, mux, "GET", "/a/b", "", nil); got.status != 200 || got.body != "subtree" {
		t.Fatalf("subtree: %d %q", got.status, got.body)
	}
}

func TestFirstPrefixBucketFiltersButDoesNotDecide(t *testing.T) {
	mux := newMux(nil)
	mux.Get("/ab", textHandler("ab"))
	mux.Get("/a/{a}", func(c *rest.Context) error { return c.Text("a:" + c.Req.Param("a")) })
	mux.Get("/{a}", func(c *rest.Context) error { return c.Text("one:" + c.Req.Param("a")) })
	mux.Get("/x/y/z", textHandler("xyz"))

	if got := dispatch(t, mux, "GET", "/ab", "", nil); got.status != 200 || got.body != "ab" {
		t.Fatalf("/ab: %d %q", got.status, got.body)
	}
	if got := dispatch(t, mux, "GET", "/a/b", "", nil); got.status != 200 || got.body != "a:b" {
		t.Fatalf("/a/b: %d %q", got.status, got.body)
	}
	if got := dispatch(t, mux, "GET", "/q", "", nil); got.status != 200 || got.body != "one:q" {
		t.Fatalf("/q: %d %q", got.status, got.body)
	}
	if got := dispatch(t, mux, "GET", "/x/y/z", "", nil); got.status != 200 || got.body != "xyz" {
		t.Fatalf("/x/y/z: %d %q", got.status, got.body)
	}
}

func TestHostFallbackAndMethodless(t *testing.T) {
	mux := newMux(nil)
	mux.Get("/shared", textHandler("hostless"))
	mux.Host("example.com").Get("/shared", textHandler("host"))
	mux.Any("/any", textHandler("any"))

	if got := dispatchHost(t, mux, "GET", "example.com:8080", "/shared"); got.status != 200 || got.body != "host" {
		t.Fatalf("host: %d %q", got.status, got.body)
	}
	if got := dispatchHost(t, mux, "GET", "other.com", "/shared"); got.status != 200 || got.body != "hostless" {
		t.Fatalf("fallback: %d %q", got.status, got.body)
	}
	if got := dispatchHost(t, mux, "PATCH", "example.com", "/any"); got.status != 200 || got.body != "any" {
		t.Fatalf("methodless: %d %q", got.status, got.body)
	}
}

func TestAllowedMethodsFallbackAndRedirectProbe(t *testing.T) {
	mux := newMux(nil)
	mux.Get("/items/{id}", textHandler("get"))
	mux.Post("/items/{id}", textHandler("post"))
	mux.Post("/docs/", textHandler("docs"))

	if got := dispatch(t, mux, "DELETE", "/items/1", "", nil); got.status != 405 || got.header.Get("Allow") != "GET, HEAD, POST" {
		t.Fatalf("allow: %d %q", got.status, got.header.Get("Allow"))
	}
	if got := dispatch(t, mux, "GET", "/docs", "", nil); got.status != 405 || got.header.Get("Allow") != "POST" {
		t.Fatalf("redirect allow: %d %q", got.status, got.header.Get("Allow"))
	}
}

func TestConflictsPanicLikeServeMux(t *testing.T) {
	for _, test := range []struct {
		name  string
		build func(*rest.Mux)
	}{
		{"duplicate", func(mux *rest.Mux) {
			mux.Get("/same", textHandler("a"))
			mux.Get("/same", textHandler("b"))
		}},
		{"equivalent wildcard names", func(mux *rest.Mux) {
			mux.Get("/users/{id}", textHandler("a"))
			mux.Get("/users/{name}", textHandler("b"))
		}},
		{"overlapping incomparable", func(mux *rest.Mux) {
			mux.Get("/a/{x}/c", textHandler("a"))
			mux.Get("/a/b/{y}", textHandler("b"))
		}},
		{"methodless and method conflict", func(mux *rest.Mux) {
			mux.Any("/a/b", textHandler("a"))
			mux.Get("/a/{x}", textHandler("b"))
		}},
		{"multi and subtree equivalent", func(mux *rest.Mux) {
			mux.Get("/{x...}", textHandler("a"))
			mux.Get("/", textHandler("b"))
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			mux := newMux(nil)
			test.build(mux)
			defer func() {
				if recovered := recover(); recovered == nil {
					t.Fatal("expected conflict panic")
				}
			}()
			mux.Handle(mustNewEngine(t))
		})
	}
}

func TestAllowedRegistrationCombinations(t *testing.T) {
	for _, test := range []struct {
		name  string
		build func(*rest.Mux)
	}{
		{"GET and HEAD same path", func(mux *rest.Mux) {
			mux.Get("/x", textHandler("get"))
			mux.Head("/x", textHandler("head"))
		}},
		{"methodless general and GET static", func(mux *rest.Mux) {
			mux.Any("/a/{x}", textHandler("any"))
			mux.Get("/a/b", textHandler("get"))
		}},
		{"trailing slash and end marker", func(mux *rest.Mux) {
			mux.Get("/a/", textHandler("subtree"))
			mux.Get("/a/{$}", textHandler("exact"))
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			mux := newMux(nil)
			test.build(mux)
			mux.Handle(mustNewEngine(t))
		})
	}
}

func TestInvalidPatternsPanicLikeServeMux(t *testing.T) {
	for _, pattern := range []string{
		"/a/{x...}/b",
		"/a/x{x}",
		"/a/{x",
		"/a/{x}{y}",
		"/a/{id}/{id}",
		"/a/{...}",
		"/a/{1x}",
		"/a/{$}/b",
		"/a/../b",
		"/a//b",
	} {
		t.Run(pattern, func(t *testing.T) {
			mux := newMux(nil)
			mux.Get(pattern, textHandler("a"))
			defer func() {
				if recovered := recover(); recovered == nil {
					t.Fatal("expected invalid-pattern panic")
				} else if !strings.Contains(recovered.(string), "invalid pattern") {
					t.Fatalf("panic: %v", recovered)
				}
			}()
			mux.Handle(mustNewEngine(t))
		})
	}
}

func TestInvalidMethodAndHostPanicLikeServeMux(t *testing.T) {
	for name, register := range map[string]func(*rest.Mux){
		"method": func(mux *rest.Mux) { mux.Method("GET POST", "/", textHandler("a")) },
		"host": func(mux *rest.Mux) {
			mux.Host("{bad}").Get("/", textHandler("a"))
		},
	} {
		t.Run(name, func(t *testing.T) {
			mux := newMux(nil)
			register(mux)
			defer func() {
				if recovered := recover(); recovered == nil {
					t.Fatal("expected invalid-pattern panic")
				} else if !strings.Contains(recovered.(string), "invalid pattern") {
					t.Fatalf("panic: %v", recovered)
				}
			}()
			mux.Handle(mustNewEngine(t))
		})
	}
}

func TestFastMatchesServeMux(t *testing.T) {
	type registered struct {
		method string
		path   string
		body   string
	}

	routes := []registered{
		{"GET", "/a/b/z", "abz"},
		{"GET", "/a/{x}/c", "axc"},
		{"GET", "/a/{x}", "ax"},
		{"GET", "/a/", "sub"},
		{"GET", "/a/{$}", "exact"},
		{"GET", "/docs/{path...}", "docs"},
		{"POST", "/users/{id}", "post"},
		{"GET", "/users/{id}/posts/{post}", "posts"},
		{"GET", "/ab", "ab"},
		{"GET", "/{x}", "rootwild"},
		{"GET", "/g/h/i", "ghi"},
		{"GET", "/g/{x}/j", "gxj"},
		{"GET", "/a/b/{$}", "abslash"},
	}

	mux := newMux(nil)
	native := http.NewServeMux()
	for _, route := range routes {
		body := route.body
		mux.Method(route.method, route.path, textHandler(body))
		native.HandleFunc(route.method+" "+route.path, func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodHead {
				_, _ = w.Write([]byte(body))
			}
		})
	}

	for _, test := range []struct {
		method string
		target string
	}{
		{"GET", "/"},
		{"GET", "/a/b/z"},
		{"GET", "/a/b/c"},
		{"GET", "/a/b"},
		{"GET", "/a/b/"},
		{"GET", "/a/b/x"},
		{"GET", "/a/b/x/y"},
		{"GET", "/a/"},
		{"GET", "/a"},
		{"GET", "/docs/"},
		{"GET", "/docs/a/b"},
		{"GET", "/docs?q=1"},
		{"GET", "/users/7/posts/9"},
		{"HEAD", "/users/7/posts/9"},
		{"POST", "/users/7"},
		{"DELETE", "/users/7"},
		{"POST", "/users/7/posts/9"},
		{"GET", "/ab"},
		{"GET", "/z"},
		{"GET", "/missing"},
		{"GET", "/g/h/i"},
		{"GET", "/g/h/j"},
		{"GET", "/a//b"},
		{"GET", "/a/../a/b"},
		{"GET", "/a/%2e%2e/a/b"},
		{"GET", "/a/%2e/b"},
		{"GET", "/a/b%2Fc"},
		{"GET", "/a%2Fb"},
		{"GET", "/docs%2Fa"},
		{"GET", "/ab%2Fc"},
		{"HEAD", "/a"},
		{"HEAD", "/docs"},
		{"GET", "/a/b?x=%2F"},
	} {
		got := dispatch(t, mux, test.method, test.target, "", nil)

		rec := httptest.NewRecorder()
		request := httptest.NewRequest(test.method, test.target, nil)
		request.Host = "example.com"
		native.ServeHTTP(rec, request)
		result := rec.Result()

		if got.status != rec.Code || got.body != rec.Body.String() ||
			got.header.Get("Allow") != result.Header.Get("Allow") ||
			got.header.Get("Location") != result.Header.Get("Location") {
			t.Fatalf("%s %s: fast=(%d %q allow=%q loc=%q) native=(%d %q allow=%q loc=%q)",
				test.method, test.target,
				got.status, got.body, got.header.Get("Allow"), got.header.Get("Location"),
				rec.Code, rec.Body.String(), result.Header.Get("Allow"), result.Header.Get("Location"))
		}
		if rec.Code == http.StatusTemporaryRedirect ||
			rec.Code == http.StatusNotFound ||
			rec.Code == http.StatusMethodNotAllowed {
			if got.header.Get("Content-Type") != result.Header.Get("Content-Type") ||
				got.header.Get("X-Content-Type-Options") != result.Header.Get("X-Content-Type-Options") {
				t.Fatalf("%s %s headers: fast=(%q %q) native=(%q %q)",
					test.method, test.target,
					got.header.Get("Content-Type"), got.header.Get("X-Content-Type-Options"),
					result.Header.Get("Content-Type"), result.Header.Get("X-Content-Type-Options"))
			}
		}
	}
}
