// SPDX-License-Identifier: AGPL-3.0-or-later

// Package cluster presents independent Incus hosts through the API of an Incus cluster, so that the unmodified
// Incus web UI manages all of them at once. Every host keeps its own database;
// only the changes that a silent host has missed are recorded, by the agent.
package cluster

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httputil"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"hostweave/internal/mesh"
	"hostweave/internal/system"
)

// Member is one host. Requests given to its Transport reach the Incus on that host.
type Member struct {
	ID        int
	Name      string
	URL       string
	Online    bool
	Instances []mesh.Instance // last known, also when the host does not answer
	Transport http.RoundTripper
}

// Server answers the cluster API. The functions come from the agent.
type Server struct {
	Members func() []Member // this host comes first
	Move    func(name, project string, from, to int) (mesh.Job, error)
	Job     func(id string) (mesh.Job, bool)
	Record  func([]mesh.Edit) error // keeps changes for hosts that will make them later
	Missed  func() []mesh.Edit      // those still waiting

	mu      sync.Mutex
	owners  map[string]int            // operation -> host, only to save a search
	pending map[string]map[string]any // definitions announced per host, see createShared
	moves   map[string]*move
}

const (
	callTimeout  = 10 * time.Second
	writeTimeout = 2 * time.Minute
	maxJSON      = 8 << 20
	maxOwners    = 1000
)

type object = map[string]any

type apiError struct {
	Code int
	Text string
}

func (e *apiError) Error() string { return e.Text }

func fail(code int, format string, args ...any) error {
	return &apiError{code, fmt.Sprintf(format, args...)}
}

func isNotFound(err error) bool {
	var e *apiError
	return errors.As(err, &e) && e.Code == http.StatusNotFound
}

func reply(w http.ResponseWriter, metadata any, err error) {
	w.Header().Set("Content-Type", "application/json")
	if err != nil {
		code := http.StatusBadGateway
		var e *apiError
		if errors.As(err, &e) {
			code = e.Code
		}
		w.WriteHeader(code)
		_ = json.NewEncoder(w).Encode(object{"type": "error", "error": err.Error(), "error_code": code, "metadata": nil})
		return
	}
	_ = json.NewEncoder(w).Encode(object{"type": "sync", "status": "Success", "status_code": 200, "metadata": metadata})
}

// request is a parsed API request.
type request struct {
	*http.Request
	w       http.ResponseWriter
	members []Member
	path    []string // without 1.0
	query   url.Values
}

func (r *request) at(i int) string {
	if i < len(r.path) {
		return r.path[i]
	}
	return ""
}

func (r *request) read() bool { return r.Method == http.MethodGet || r.Method == http.MethodHead }

func (r *request) project() string {
	if p := r.query.Get("project"); p != "" {
		return p
	}
	return "default"
}

func (r *request) self() Member { return r.members[0] }

func (r *request) online() []Member {
	return slices.DeleteFunc(slices.Clone(r.members), func(m Member) bool { return !m.Online })
}

func (r *request) member(name string) (Member, error) {
	i := slices.IndexFunc(r.members, func(m Member) bool { return m.Name == name })
	if i < 0 {
		return Member{}, fail(http.StatusNotFound, "no host named %s", name)
	}
	if !r.members[i].Online {
		return Member{}, offline(r.members[i])
	}
	return r.members[i], nil
}

func offline(m Member) error {
	return fail(http.StatusServiceUnavailable, "host %s is not responding", m.Name)
}

func tooOld(m Member) error {
	return fail(http.StatusBadGateway, "host %s needs a newer version of Hostweave", m.Name)
}

// url returns the address of the request without the target, which a single Incus does not know.
func (r *request) url() string {
	q := url.Values{}
	for k, v := range r.query {
		if k != "target" {
			q[k] = v
		}
	}
	u := r.URL.EscapedPath()
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	return u
}

// body reads a JSON body and leaves it in place for forwarding.
func (r *request) body() (object, error) {
	b, err := io.ReadAll(io.LimitReader(r.Body, maxJSON+1))
	if err != nil {
		return nil, err
	}
	if len(b) > maxJSON {
		return nil, fail(http.StatusRequestEntityTooLarge, "the request is too large")
	}
	r.setBody(b)
	v, err := decode[object](bytes.NewReader(b))
	if err != nil {
		return nil, fail(http.StatusBadRequest, "invalid JSON")
	}
	return v, nil
}

func (r *request) setBody(b []byte) {
	r.Body = io.NopCloser(bytes.NewReader(b))
	r.ContentLength = int64(len(b))
}

func (r *request) isJSON() bool {
	t := r.Header.Get("Content-Type")
	return strings.HasPrefix(t, "application/json") || strings.HasPrefix(t, "text/plain")
}

// decode keeps numbers as they are written, because 64-bit ones do not fit in float64.
func decode[T any](r io.Reader) (T, error) {
	var v T
	d := json.NewDecoder(r)
	d.UseNumber()
	err := d.Decode(&v)
	return v, err
}

type answer struct {
	Type      string          `json:"type"`
	Error     string          `json:"error"`
	Code      int             `json:"error_code"`
	Operation string          `json:"operation"`
	Metadata  json.RawMessage `json:"metadata"`
	etag      string
}

// call sends a request to one host and waits for the operation it starts.
func (m Member) call(ctx context.Context, method, path string, in any, etag string) (answer, error) {
	limit := callTimeout
	if method != http.MethodGet {
		limit = writeTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	a, err := m.do(ctx, method, path, in, etag)
	if err != nil || a.Type != "async" {
		return a, err
	}
	done, err := m.do(ctx, http.MethodGet, a.Operation+"/wait", nil, "")
	if err != nil {
		return a, err
	}
	var op struct {
		StatusCode int `json:"status_code"`
		Err        string
	}
	if err := json.Unmarshal(done.Metadata, &op); err != nil {
		return a, err
	}
	if op.StatusCode != 200 {
		return a, fail(http.StatusBadRequest, "%s", op.Err)
	}
	return a, nil
}

func (m Member) do(ctx context.Context, method, path string, in any, etag string) (answer, error) {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return answer{}, err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://incus"+path, body)
	if err != nil {
		return answer{}, err
	}
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if etag != "" {
		req.Header.Set("If-Match", etag)
	}
	resp, err := m.Transport.RoundTrip(req)
	if err != nil {
		return answer{}, offline(m)
	}
	defer resp.Body.Close()
	a, err := decode[answer](resp.Body)
	if err != nil {
		if resp.StatusCode == http.StatusNotFound { // the agent there does not know this address
			return a, tooOld(m)
		}
		if resp.StatusCode == http.StatusBadGateway { // the agent works, its Incus does not
			return a, offline(m)
		}
		return a, fail(http.StatusBadGateway, "host %s gave an unexpected answer (%s)", m.Name, resp.Status)
	}
	if a.Type == "error" {
		return a, &apiError{resp.StatusCode, a.Error}
	}
	a.etag = resp.Header.Get("ETag")
	return a, nil
}

type result struct {
	Member
	answer
	err error
}

// all asks the hosts at the same time and returns the answers in the same order.
func all(ctx context.Context, members []Member, f func(Member) (answer, error)) []result {
	out := make([]result, len(members))
	var wg sync.WaitGroup
	for i, m := range members {
		wg.Go(func() {
			out[i].Member = m
			out[i].err = system.Guard(func() (err error) { out[i].answer, err = f(m); return err })
		})
	}
	wg.Wait()
	return out
}

func get(ctx context.Context, path string) func(Member) (answer, error) {
	return func(m Member) (answer, error) { return m.call(ctx, http.MethodGet, path, nil, "") }
}

// find returns the host that has the object. The same name may exist on several hosts, because they are independent.
func (r *request) find(path string) (Member, error) {
	found, failed := r.search(path)
	return one(found, failed)
}

// search returns the hosts that have the object, and the error of a host that could not tell.
func (r *request) search(path string) (found []Member, failed error) {
	for _, a := range all(r.Context(), r.online(), get(r.Context(), path)) {
		switch {
		case a.err == nil:
			found = append(found, a.Member)
		case !isNotFound(a.err):
			failed = a.err
		}
	}
	return found, failed
}

func one(found []Member, failed error) (Member, error) {
	switch {
	case len(found) == 1:
		return found[0], nil
	case len(found) > 1:
		return Member{}, fail(http.StatusConflict, "this name exists on hosts %s; rename one of them in the web UI of its host", names(found))
	case failed != nil:
		return Member{}, failed
	}
	return Member{}, fail(http.StatusNotFound, "not found")
}

func (r *request) findInstance(name string) (Member, error) {
	found, failed := r.search("/1.0/instances/" + url.PathEscape(name) + "?project=" + url.QueryEscape(r.project()))
	for _, o := range r.members { // also those that do not answer, from what they last reported
		if (!o.Online || failed != nil) && o.has(name, r.project()) && !slices.ContainsFunc(found, func(m Member) bool { return m.ID == o.ID }) {
			if len(found) == 0 {
				return Member{}, offline(o)
			}
			found = append(found, o)
		}
	}
	if len(found) == 1 && failed != nil && !r.read() { // a change must not guess
		return Member{}, failed
	}
	return one(found, failed)
}

func (m Member) has(instance, project string) bool {
	return slices.ContainsFunc(m.Instances, func(i mesh.Instance) bool { return i.Name == instance && i.Project == project })
}

func names(members []Member) string {
	var out []string
	for _, m := range members {
		out = append(out, m.Name)
	}
	return strings.Join(out, ", ")
}

// located tells whether the answer describes an object that lives on one host.
type located bool

// forward passes the request to one host, with streams and websockets.
func (s *Server) forward(r *request, m Member, loc located) {
	u, err := url.Parse("http://incus" + r.url())
	if err != nil {
		reply(r.w, nil, err)
		return
	}
	p := &httputil.ReverseProxy{
		Transport:     m.Transport,
		FlushInterval: -1,
		ErrorLog:      log.New(io.Discard, "", 0), // a closed console is not an error
		Rewrite: func(p *httputil.ProxyRequest) {
			p.Out.URL, p.Out.Host = u, "incus"
			for _, h := range []string{"Cookie", "Authorization", "Origin", "Referer"} { // the panel has already checked them
				p.Out.Header.Del(h)
			}
		},
		ModifyResponse: func(resp *http.Response) error {
			if resp.StatusCode == http.StatusNotFound && len(r.path) > 0 && !strings.HasPrefix(resp.Header.Get("Content-Type"), "application/json") {
				return tooOld(m)
			}
			if resp.StatusCode == http.StatusAccepted || bool(loc) && resp.StatusCode == http.StatusOK {
				return s.locate(resp, m)
			}
			return nil
		},
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, err error) {
			var e *apiError
			if !errors.As(err, &e) {
				err = offline(m)
			}
			reply(w, nil, err)
		},
	}
	p.ServeHTTP(r.w, r.Request)
}

// locate writes the host name into a JSON answer, where a single Incus puts "none".
func (s *Server) locate(resp *http.Response, m Member) error {
	if !strings.HasPrefix(resp.Header.Get("Content-Type"), "application/json") {
		return nil
	}
	v, err := decode[object](resp.Body)
	_ = resp.Body.Close()
	if err != nil {
		return err
	}
	if md, ok := v["metadata"].(object); ok {
		md["location"] = m.Name
		if v["type"] == "async" {
			s.remember(md, m)
		}
	}
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	resp.Body, resp.ContentLength = io.NopCloser(bytes.NewReader(b)), int64(len(b))
	resp.Header.Set("Content-Length", fmt.Sprint(len(b)))
	return nil
}

func (s *Server) remember(op object, m Member) {
	id, _ := op["id"].(string)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.owners == nil || len(s.owners) > maxOwners {
		s.owners = map[string]int{}
	}
	s.owners[id] = m.ID
}

// ServeHTTP expects a request from a person allowed to control all hosts.
func (s *Server) ServeHTTP(w http.ResponseWriter, hr *http.Request) {
	r := &request{Request: hr, w: w, members: s.Members(), query: hr.URL.Query()}
	if n, err := strconv.Atoi(r.query.Get("recursion")); err != nil || n <= 0 { // Incus takes anything else for no recursion
		r.query.Del("recursion")
	}
	for i, p := range strings.Split(strings.Trim(hr.URL.EscapedPath(), "/"), "/") {
		v, err := url.PathUnescape(p)
		if err != nil {
			reply(w, nil, fail(http.StatusBadRequest, "invalid address"))
			return
		}
		if i == 0 && v != "1.0" { // the web UI itself and its documentation
			s.forward(r, r.self(), false)
			return
		}
		if i > 0 {
			r.path = append(r.path, v)
		}
	}
	if err := s.route(r); err != nil {
		reply(w, nil, err)
	}
}
