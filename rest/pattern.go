package rest

// Pattern identifies one route registration: an optional method, an optional
// host, and a path. An empty Method matches every method; an empty Host matches
// every host. Path uses http.ServeMux syntax, such as /users/{id}.
type Pattern struct {
	Method string
	Host   string
	Path   string
}

// String renders the pattern in http.ServeMux syntax, where a method and host are
// the optional leading fields of one pattern string.
func (p Pattern) String() string {
	target := p.Host + p.Path
	if p.Method == "" {
		return target
	}

	return p.Method + " " + target
}
