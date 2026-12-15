package fast

import (
	"errors"
	"fmt"
	"net/url"
	stdpath "path"
	"sort"
	"strings"
	"unicode"

	"github.com/Cappucci-no/luna/rest/engine"
)

// pathPrefixLen is the number of leading path bytes used by the route index.
// Fiber indexes per-method candidate lists by a short static prefix and keeps
// routes without such a prefix in a global list that is consulted for every
// request. The prefix is only a filter; match decides the route.
const pathPrefixLen = 3

type segmentKind uint8

const (
	segmentLiteral segmentKind = iota
	segmentSingle
	segmentMulti
)

// segment is one compiled piece of a ServeMux-style path pattern.
//
// A literal segment has literal set (the special "/" literal comes from {$}).
// A single wildcard captures exactly one non-trailing-slash segment. A multi
// wildcard is always last and captures the rest of the path; an empty name is
// the anonymous trailing-slash wildcard.
type segment struct {
	kind    segmentKind
	literal string
	name    string
}

// routeEntry is one registered pattern with its compiled segments and the
// endpoint to run on a match.
type routeEntry struct {
	method   string
	host     string
	pattern  string
	ep       engine.Endpoint
	segments []segment
	key      string
}

// tree is the route index. Routes with a host live in their own hostIndex and
// are tried before the host-agnostic index, as in http.ServeMux. Both maps stay
// nil for an application without host-scoped routes.
type tree struct {
	hosts map[string]*hostIndex
	any   *hostIndex
}

// hostIndex holds every route for one host scope. Conflicts are checked across
// all methods in the scope, while each method gets its own candidate buckets.
type hostIndex struct {
	routes  []*routeEntry
	methods map[string]*methodIndex
}

// methodIndex is one Fiber-style search structure for a single method:
// buckets keyed by the first three static path bytes, plus the "global" bucket
// for routes whose static prefix is shorter than pathPrefixLen. Each bucket is
// kept in specificity order so the first matching candidate wins.
type methodIndex struct {
	buckets map[string][]*routeEntry
}

func newTree() *tree {
	return &tree{}
}

func newHostIndex() *hostIndex {
	return &hostIndex{methods: make(map[string]*methodIndex)}
}

// add compiles and registers one route. Invalid and conflicting patterns panic,
// matching the behavior of http.ServeMux.Handle when a Route is handed to it.
func (t *tree) add(host, method, path string, ep engine.Endpoint) {
	if method != "" && !validMethod(method) {
		panic(fmt.Sprintf("rest/engine/fast: invalid pattern %q: invalid method %q",
			patternName(method, host, path), method))
	}
	if strings.Contains(host, "{") {
		panic(fmt.Sprintf("rest/engine/fast: invalid pattern %q: host contains '{' (missing initial '/'?)",
			patternName(method, host, path)))
	}

	segments, err := parseSegments(method, path)
	if err != nil {
		panic(fmt.Sprintf("rest/engine/fast: invalid pattern %q: %v", patternName(method, host, path), err))
	}

	entry := &routeEntry{
		method:   method,
		host:     host,
		pattern:  path,
		ep:       ep,
		segments: segments,
		key:      bucketKey(staticPrefix(segments)),
	}

	var scope *hostIndex
	if host == "" {
		if t.any == nil {
			t.any = newHostIndex()
		}
		scope = t.any
	} else {
		if t.hosts == nil {
			t.hosts = make(map[string]*hostIndex)
		}
		scope = t.hosts[host]
		if scope == nil {
			scope = newHostIndex()
			t.hosts[host] = scope
		}
	}

	for _, existing := range scope.routes {
		rel := combineRelationships(compareMethods(method, existing.method), comparePaths(segments, existing.segments))
		if rel == equivalent || rel == overlaps {
			panic(fmt.Sprintf("rest/engine/fast: pattern %q conflicts with pattern %q",
				patternName(method, host, path), patternName(existing.method, existing.host, existing.pattern)))
		}
	}
	scope.routes = append(scope.routes, entry)

	index := scope.methods[method]
	if index == nil {
		index = &methodIndex{buckets: map[string][]*routeEntry{}}
		scope.methods[method] = index
	}
	candidates := append(index.buckets[entry.key], entry)
	sort.Slice(candidates, func(i, j int) bool { return routeLess(candidates[i], candidates[j]) })
	index.buckets[entry.key] = candidates
}

// route looks up host, method and path. It returns one of: a matched endpoint
// and params; a trailing-slash redirect target; or the methods allowed when the
// path matches but the method does not.
func (t *tree) route(host, method, path, decodedPath string, params []param) route {
	entry, matchedParams, matched := t.match(host, method, path, decodedPath, params)

	// Like ServeMux, a path without a trailing slash redirects when adding one
	// produces an exact match, even when a more general pattern already matches.
	// The probe uses its own scratch because a successful redirect returns no
	// params and a failed probe must not overwrite the matched route's captures.
	if (!matched || !entry.exact(path)) && path != "" && !strings.HasSuffix(path, "/") {
		target := path + "/"
		var probe [4]param
		if redirectEntry, _, ok := t.match(host, method, target, decodedPath+"/", probe[:0]); ok && redirectEntry.exact(target) {
			return route{redirect: target}
		}
	}

	if matched {
		return route{ep: entry.ep, params: matchedParams}
	}

	return route{allowed: t.allowedMethods(host, path, decodedPath)}
}

// match finds a route for host, method and path, trying a host-specific index
// before falling back to the host-agnostic one. params is the scratch buffer
// used to collect captures without an allocation per candidate.
func (t *tree) match(host, method, path, decodedPath string, params []param) (*routeEntry, []param, bool) {
	if host != "" {
		if scope := t.hosts[host]; scope != nil {
			if entry, captured, ok := scope.lookup(method, path, decodedPath, params); ok {
				return entry, captured, true
			}
		}
	}
	if t.any != nil {
		if entry, captured, ok := t.any.lookup(method, path, decodedPath, params); ok {
			return entry, captured, true
		}
	}

	return nil, nil, false
}

// lookup prefers the exact method, then GET for HEAD, then a methodless route.
func (h *hostIndex) lookup(method, path, decodedPath string, params []param) (*routeEntry, []param, bool) {
	if index := h.methods[method]; index != nil {
		if entry, captured, ok := index.find(path, decodedPath, params); ok {
			return entry, captured, true
		}
	}

	if method == "HEAD" {
		if index := h.methods["GET"]; index != nil {
			if entry, captured, ok := index.find(path, decodedPath, params); ok {
				return entry, captured, true
			}
		}
	}

	if method != "" {
		if index := h.methods[""]; index != nil {
			if entry, captured, ok := index.find(path, decodedPath, params); ok {
				return entry, captured, true
			}
		}
	}

	return nil, nil, false
}

// find scans the candidates for one method. The global list and the list for
// the request's three-byte prefix are merged in specificity order; the prefix
// key only filters, every candidate still runs the full pattern match.
func (m *methodIndex) find(path, decodedPath string, params []param) (*routeEntry, []param, bool) {
	global := m.buckets[""]
	key := requestBucket(decodedPath)
	if key == "" {
		return findIn(global, path, params)
	}

	specific := m.buckets[key]
	switch {
	case len(global) == 0:
		return findIn(specific, path, params)
	case len(specific) == 0:
		return findIn(global, path, params)
	}

	i, j := 0, 0
	for i < len(global) || j < len(specific) {
		var candidate *routeEntry
		if j >= len(specific) || (i < len(global) && !routeLess(specific[j], global[i])) {
			candidate = global[i]
			i++
		} else {
			candidate = specific[j]
			j++
		}
		if captured, ok := candidate.match(path, params[:0]); ok {
			return candidate, captured, true
		}
	}

	return nil, nil, false
}

func findIn(routes []*routeEntry, path string, params []param) (*routeEntry, []param, bool) {
	for _, route := range routes {
		if captured, ok := route.match(path, params[:0]); ok {
			return route, captured, true
		}
	}

	return nil, nil, false
}

// match reports whether r matches path and returns the captured wildcards in
// params. It resets params before filling it; the caller owns the backing array.
func (r *routeEntry) match(path string, params []param) ([]param, bool) {
	if path == "" || path[0] != '/' {
		return nil, false
	}

	params = params[:0]
	rest := path
	for _, seg := range r.segments {
		if rest == "" {
			// A trailing-slash wildcard or {name...} needs the slash that
			// precedes the remainder; /a/{x...} does not match /a.
			return nil, false
		}
		first, next := firstSegment(rest)
		switch seg.kind {
		case segmentLiteral:
			if seg.literal == "/" {
				if rest != "/" {
					return nil, false
				}
			} else if first != seg.literal {
				return nil, false
			}
			rest = next
		case segmentSingle:
			if rest == "/" {
				return nil, false
			}
			params = append(params, param{name: seg.name, value: first})
			rest = next
		case segmentMulti:
			if seg.name != "" {
				params = append(params, param{name: seg.name, value: pathUnescape(rest[1:])})
			}
			return params, true
		default:
			return nil, false
		}
	}

	return params, rest == ""
}

// exact reports whether r is an exact match for path rather than a non-empty
// multi-wildcard subtree match. It mirrors ServeMux's exactMatch.
func (r *routeEntry) exact(path string) bool {
	if r.segments[len(r.segments)-1].kind != segmentMulti {
		return true
	}
	if len(path) > 0 && path[len(path)-1] != '/' {
		return false
	}

	return len(r.segments) == strings.Count(path, "/")
}

// firstSegment splits one leading slash-delimited segment off path. The path
// must begin with "/"; a lone trailing slash is returned as the "/" segment.
func firstSegment(path string) (seg, rest string) {
	if path == "/" {
		return "/", ""
	}
	path = path[1:]
	i := strings.IndexByte(path, '/')
	if i < 0 {
		i = len(path)
	}

	return pathUnescape(path[:i]), path[i:]
}

// allowedMethods collects the methods that would match path (and path+"/", as
// ServeMux does for redirects) across the host-specific and hostless indexes.
func (t *tree) allowedMethods(host, path, decodedPath string) []string {
	set := map[string]bool{}
	t.collectAllowed(host, path, decodedPath, set)
	if path != "" && !strings.HasSuffix(path, "/") {
		t.collectAllowed(host, path+"/", decodedPath+"/", set)
	}
	if set["GET"] {
		set["HEAD"] = true
	}

	allowed := make([]string, 0, len(set))
	for method := range set {
		allowed = append(allowed, method)
	}
	sort.Strings(allowed)

	return allowed
}

func (t *tree) collectAllowed(host, path, decodedPath string, set map[string]bool) {
	if host != "" {
		if scope := t.hosts[host]; scope != nil {
			scope.collectAllowed(path, decodedPath, set)
		}
	}
	if t.any != nil {
		t.any.collectAllowed(path, decodedPath, set)
	}
}

func (h *hostIndex) collectAllowed(path, decodedPath string, set map[string]bool) {
	for method, index := range h.methods {
		if method == "" {
			continue
		}
		if _, _, ok := index.find(path, decodedPath, nil); ok {
			set[method] = true
		}
	}
}

// bucketKey returns the first pathPrefixLen bytes of prefix, or "" for the
// global bucket.
func bucketKey(prefix string) string {
	if len(prefix) < pathPrefixLen {
		return ""
	}

	return prefix[:pathPrefixLen]
}

// requestBucket returns the lookup key for a request path.
func requestBucket(path string) string {
	if len(path) < pathPrefixLen {
		return ""
	}

	return path[:pathPrefixLen]
}

// staticPrefix builds the literal path bytes of a pattern up to its first
// wildcard (or {$}). It is the prefix Fiber's router would use to bucket the
// route, and is always at most the actual matched path.
func staticPrefix(segments []segment) string {
	var prefix strings.Builder
	for _, seg := range segments {
		prefix.WriteByte('/')
		if seg.kind != segmentLiteral || seg.literal == "/" {
			break
		}
		prefix.WriteString(seg.literal)
	}

	return prefix.String()
}

// routeLess orders candidates most-specific first. Literal segments sort before
// single wildcards, which sort before multi wildcards; differing literals are
// disjoint and only need a deterministic order. This total order extends the
// ServeMux precedence rule, so the first matching candidate in a bucket is the
// route ServeMux would choose.
func routeLess(a, b *routeEntry) bool {
	for i := 0; i < len(a.segments) && i < len(b.segments); i++ {
		sa, sb := a.segments[i], b.segments[i]
		ra, rb := segmentRank(sa.kind), segmentRank(sb.kind)
		if ra != rb {
			return ra < rb
		}
		if sa.kind == segmentLiteral && sa.literal != sb.literal {
			return sa.literal < sb.literal
		}
	}
	if len(a.segments) != len(b.segments) {
		return len(a.segments) < len(b.segments)
	}

	return a.pattern < b.pattern
}

func segmentRank(kind segmentKind) int {
	switch kind {
	case segmentLiteral:
		return 0
	case segmentSingle:
		return 1
	case segmentMulti:
		return 2
	default:
		return 3
	}
}

// parseSegments parses the path part of a ServeMux pattern. Method, host and
// path are already separated by the engine contract; this applies the path
// grammar of http.ServeMux.parsePattern.
func parseSegments(method, pattern string) ([]segment, error) {
	if pattern == "" || pattern[0] != '/' {
		return nil, errors.New("path must begin with /")
	}
	if method != "" && method != "CONNECT" && pattern != cleanPath(pattern) {
		return nil, errors.New("non-CONNECT pattern with unclean path can never match")
	}

	var segments []segment
	seen := map[string]bool{}
	rest := pattern
	for len(rest) > 0 {
		rest = rest[1:] // invariant: rest[0] == '/'
		if len(rest) == 0 {
			// A trailing slash is an anonymous multi wildcard.
			segments = append(segments, segment{kind: segmentMulti})
			break
		}

		i := strings.IndexByte(rest, '/')
		if i < 0 {
			i = len(rest)
		}
		raw, remaining := rest[:i], rest[i:]
		rest = remaining

		if j := strings.IndexByte(raw, '{'); j < 0 {
			segments = append(segments, segment{kind: segmentLiteral, literal: pathUnescape(raw)})
			continue
		} else if j != 0 {
			return nil, errors.New("bad wildcard segment (must start with '{')")
		} else if raw[len(raw)-1] != '}' {
			return nil, errors.New("bad wildcard segment (must end with '}')")
		}

		name := raw[1 : len(raw)-1]
		if name == "$" {
			if rest != "" {
				return nil, errors.New("{$} not at end")
			}
			// {$} matches only the trailing slash; represent it as the special
			// literal "/" so it is more specific than a wildcard or subtree.
			segments = append(segments, segment{kind: segmentLiteral, literal: "/"})
			break
		}

		multi := strings.HasSuffix(name, "...")
		if multi {
			name = strings.TrimSuffix(name, "...")
			if rest != "" {
				return nil, errors.New("{...} wildcard not at end")
			}
		}
		if name == "" {
			return nil, errors.New("empty wildcard")
		}
		if !validWildcardName(name) {
			return nil, fmt.Errorf("bad wildcard name %q", name)
		}
		if seen[name] {
			return nil, fmt.Errorf("duplicate wildcard name %q", name)
		}
		seen[name] = true

		kind := segmentSingle
		if multi {
			kind = segmentMulti
		}
		segments = append(segments, segment{kind: kind, name: name})
	}

	return segments, nil
}

// validWildcardName reports whether s is a valid Go identifier, matching the
// wildcard-name rule of http.ServeMux patterns.
func validWildcardName(s string) bool {
	if s == "" {
		return false
	}
	for i, c := range s {
		if !unicode.IsLetter(c) && c != '_' && (i == 0 || !unicode.IsDigit(c)) {
			return false
		}
	}

	return true
}

func pathUnescape(s string) string {
	u, err := url.PathUnescape(s)
	if err != nil {
		return s
	}

	return u
}

// cleanPath is net/http's canonical path form: dot and empty segments removed,
// with a trailing slash preserved.
func cleanPath(p string) string {
	if p == "" {
		return "/"
	}
	if p[0] != '/' {
		p = "/" + p
	}
	np := stdpath.Clean(p)
	if p[len(p)-1] == '/' && np != "/" {
		if len(p) == len(np)+1 && strings.HasPrefix(p, np) {
			np = p
		} else {
			np += "/"
		}
	}

	return np
}

// validMethod reports whether method is a non-empty HTTP token, matching the
// method rule of http.ServeMux.parsePattern.
func validMethod(method string) bool {
	if method == "" {
		return false
	}
	for i := 0; i < len(method); i++ {
		c := method[i]
		if c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' {
			continue
		}
		switch c {
		case '!', '#', '$', '%', '&', '\'', '*', '+', '-', '.', '^', '_', '`', '|', '~':
			continue
		}
		return false
	}

	return true
}

func patternName(method, host, path string) string {
	name := host + path
	if method != "" {
		name = method + " " + name
	}

	return name
}

// relationship is how two ServeMux patterns' request sets relate.
type relationship uint8

const (
	equivalent relationship = iota
	moreGeneral
	moreSpecific
	disjoint
	overlaps
)

// combineRelationships composes the relationship between the method parts and
// the path parts of two patterns, following net/http's combineRelationships.
func combineRelationships(a, b relationship) relationship {
	switch a {
	case equivalent:
		return b
	case disjoint:
		return disjoint
	case overlaps:
		if b == disjoint {
			return disjoint
		}
		return overlaps
	case moreGeneral, moreSpecific:
		switch b {
		case equivalent:
			return a
		case inverseRelationship(a):
			return overlaps
		default:
			return b
		}
	default:
		return disjoint
	}
}

func inverseRelationship(r relationship) relationship {
	switch r {
	case moreSpecific:
		return moreGeneral
	case moreGeneral:
		return moreSpecific
	default:
		return r
	}
}

// compareMethods follows net/http: empty matches all methods, GET also matches
// HEAD, and all other methods only match themselves.
func compareMethods(a, b string) relationship {
	if a == b {
		return equivalent
	}
	if a == "" {
		return moreGeneral
	}
	if b == "" {
		return moreSpecific
	}
	if a == "GET" && b == "HEAD" {
		return moreGeneral
	}
	if b == "GET" && a == "HEAD" {
		return moreSpecific
	}

	return disjoint
}

func comparePaths(a, b []segment) relationship {
	if len(a) != len(b) && a[len(a)-1].kind != segmentMulti && b[len(b)-1].kind != segmentMulti {
		return disjoint
	}

	rel := equivalent
	for i := 0; i < len(a) && i < len(b); i++ {
		rel = combineRelationships(rel, compareSegments(a[i], b[i]))
		if rel == disjoint {
			return rel
		}
	}
	if len(a) == len(b) {
		return rel
	}
	if len(a) < len(b) && a[len(a)-1].kind == segmentMulti {
		return combineRelationships(rel, moreGeneral)
	}
	if len(b) < len(a) && b[len(b)-1].kind == segmentMulti {
		return combineRelationships(rel, moreSpecific)
	}

	return disjoint
}

func compareSegments(a, b segment) relationship {
	am, bm := a.kind == segmentMulti, b.kind == segmentMulti
	if am && bm {
		return equivalent
	}
	if am {
		return moreGeneral
	}
	if bm {
		return moreSpecific
	}

	aw, bw := a.kind == segmentSingle, b.kind == segmentSingle
	if aw && bw {
		return equivalent
	}
	if aw {
		if b.literal == "/" {
			return disjoint
		}
		return moreGeneral
	}
	if bw {
		if a.literal == "/" {
			return disjoint
		}
		return moreSpecific
	}
	if a.literal == b.literal {
		return equivalent
	}

	return disjoint
}
