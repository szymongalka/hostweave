// SPDX-License-Identifier: AGPL-3.0-or-later

package cluster

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/coder/websocket"

	"hostweave/internal/system"
)

// move is a move of an instance between hosts, shown as an operation of the cluster.
type move struct {
	id, job, host, resource, project string
	started, changed                 time.Time
	text, status, err                string
}

const (
	moveLost = time.Minute // the source host knows nothing about the move any more
	moveKept = time.Minute // a finished one stays visible
)

func (s *Server) startMove(r *request, from Member, target string, body object) error {
	to, err := r.member(target)
	if err != nil {
		return err
	}
	pool, _ := body["pool"].(string)
	project, _ := body["project"].(string)
	name, _ := body["name"].(string)
	if pool != "" || project != "" && project != r.project() || name != "" && name != r.at(1) || body["devices"] != nil || r.at(2) != "" {
		return fail(http.StatusNotImplemented, "move the instance to the other host first, then change its pool, project or name")
	}
	j, err := s.Move(r.at(1), r.project(), from.ID, to.ID)
	if err != nil {
		return fail(http.StatusBadRequest, "%s", err.Error())
	}
	now := time.Now()
	m := &move{id: newID(), job: j.ID, host: from.Name, project: r.project(), started: now, changed: now, text: j.Text, status: "Running",
		resource: "/1.0/instances/" + url.PathEscape(r.at(1)) + "?project=" + url.QueryEscape(r.project())}
	s.mu.Lock()
	if s.moves == nil {
		s.moves = map[string]*move{}
	}
	s.moves[m.id] = m
	op := m.operation()
	s.mu.Unlock()
	r.w.Header().Set("Content-Type", "application/json")
	r.w.WriteHeader(http.StatusAccepted)
	_ = json.NewEncoder(r.w).Encode(object{"type": "async", "status": "Operation created", "status_code": 100, "operation": "/1.0/operations/" + m.id, "metadata": op})
	return nil
}

func newID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	b[6], b[8] = b[6]&0x0f|0x40, b[8]&0x3f|0x80 // a random UUID
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
}

func (m *move) operation() object {
	code := map[string]int{"Running": 103, "Success": 200, "Failure": 400}[m.status]
	return object{
		"id": m.id, "class": "task", "description": "Migrating instance", "created_at": m.started, "updated_at": m.changed,
		"status": m.status, "status_code": code, "resources": object{"instances": []string{m.resource}},
		"metadata": object{"progress": m.text}, "may_cancel": false, "err": m.err, "location": m.host,
	}
}

// allMoves refreshes the moves from the jobs of the agents and returns them.
func (s *Server) allMoves() []move {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []move
	now := time.Now()
	online := map[string]bool{}
	if len(s.moves) > 0 {
		for _, m := range s.Members() {
			online[m.Name] = m.Online
		}
	}
	for id, m := range s.moves {
		if m.status == "Running" {
			j, ok := s.Job(m.job)
			switch {
			case !ok:
				if now.Sub(m.changed) > moveLost {
					m.status, m.err, m.changed = "Failure", "the source host was restarted or removed; check where the instance is", now
				}
			case j.Done && j.Error:
				m.status, m.err, m.text, m.changed = "Failure", j.Text, j.Text, now
			case j.Done:
				m.status, m.text, m.changed = "Success", j.Text, now
			case online[m.host]:
				m.text, m.changed = j.Text, now
			case now.Sub(m.changed) > moveLost: // its last report says that the move goes on
				m.status, m.err, m.changed = "Failure", "host "+m.host+" is not responding; when it is back, check where the instance is", now
			}
		} else if now.Sub(m.changed) > moveKept {
			delete(s.moves, id)
			continue
		}
		out = append(out, *m)
	}
	return out
}

func (s *Server) operations(r *request) error {
	id := r.at(1)
	if id == "" {
		if !r.read() {
			return unsupported()
		}
		return s.operationList(r)
	}
	for _, m := range s.allMoves() {
		if m.id != id {
			continue
		}
		if len(r.path) == 2 && r.read() {
			reply(r.w, m.operation(), nil)
			return nil
		}
		if r.at(2) == "wait" && r.read() {
			return s.waitMove(r, m)
		}
		return fail(http.StatusBadRequest, "a move between hosts cannot be cancelled")
	}
	s.mu.Lock()
	owner := s.owners[id]
	s.mu.Unlock()
	loc := located(len(r.path) == 2 && r.read())
	for _, m := range r.members {
		if m.ID == owner {
			if !m.Online { // "not found" would mean that the operation has ended
				return offline(m)
			}
			s.forward(r, m, loc)
			return nil
		}
	}
	m, err := r.find("/1.0/operations/" + url.PathEscape(id))
	if err != nil {
		return err
	}
	s.forward(r, m, loc)
	return nil
}

func (s *Server) waitMove(r *request, m move) error {
	ctx := r.Context()
	if sec, err := strconv.Atoi(r.query.Get("timeout")); err == nil && sec >= 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, time.Duration(sec)*time.Second)
		defer cancel()
	}
	tick := time.NewTicker(500 * time.Millisecond)
	defer tick.Stop()
	for m.status == "Running" {
		select {
		case <-ctx.Done():
			reply(r.w, m.operation(), nil)
			return nil
		case <-tick.C:
		}
		for _, now := range s.allMoves() {
			if now.id == m.id {
				m = now
			}
		}
	}
	reply(r.w, m.operation(), nil)
	return nil
}

func (s *Server) operationList(r *request) error {
	out := map[string][]any{}
	for _, a := range all(r.Context(), r.online(), get(r.Context(), r.url())) {
		if a.err != nil {
			if a.ID == r.self().ID {
				return a.err
			}
			continue
		}
		groups, err := decode[map[string][]any](strings.NewReader(string(a.Metadata)))
		if err != nil {
			return err
		}
		for status, ops := range groups {
			for _, op := range ops {
				if o, ok := op.(object); ok {
					o["location"] = a.Name
				}
				out[status] = append(out[status], op)
			}
		}
	}
	for _, m := range s.allMoves() {
		if r.query.Get("all-projects") != "true" && m.project != r.project() {
			continue
		}
		k := strings.ToLower(m.status)
		if r.query.Get("recursion") == "" {
			out[k] = append(out[k], "/1.0/operations/"+m.id)
		} else {
			out[k] = append(out[k], m.operation())
		}
	}
	reply(r.w, out, nil)
	return nil
}

const (
	eventRetry = 3 * time.Second
	eventPing  = 30 * time.Second
	eventWrite = 10 * time.Second
	maxEvent   = 16 << 20
)

// events joins the event streams of all hosts into one. A host that goes away comes back into it by itself.
func (s *Server) events(r *request) error {
	// The panel has already compared Origin with its own address, which behind a proxy differs from Host.
	conn, err := websocket.Accept(r.w, r.Request, &websocket.AcceptOptions{InsecureSkipVerify: true})
	if err != nil {
		return nil // Accept has already answered
	}
	defer func() { _ = conn.CloseNow() }()
	ctx, cancel := context.WithCancel(conn.CloseRead(r.Context()))
	defer cancel()
	out := make(chan []byte, 64)
	url := r.url()
	streams := map[int]bool{}
	follow := func() {
		for _, m := range s.Members() {
			if m.Online && !streams[m.ID] {
				streams[m.ID] = true
				go func() {
					for ctx.Err() == nil {
						_ = system.Guard(func() error { m.follow(ctx, url, out); return nil })
						select {
						case <-ctx.Done():
						case <-time.After(eventRetry):
						}
					}
				}()
			}
		}
	}
	follow()
	send := func(b []byte) error {
		c, stop := context.WithTimeout(ctx, eventWrite)
		defer stop()
		return conn.Write(c, websocket.MessageText, b)
	}
	wants := func(kind string) bool { // like Incus, which sends all kinds when none is named
		types := r.query.Get("type")
		return types == "" || slices.Contains(strings.Split(types, ","), kind)
	}
	sent := map[string]string{}
	tick, ping := time.NewTicker(time.Second), time.NewTicker(eventPing)
	defer tick.Stop()
	defer ping.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case b := <-out:
			if send(b) != nil {
				return nil
			}
		case <-ping.C:
			c, stop := context.WithTimeout(ctx, eventWrite)
			err := conn.Ping(c)
			stop()
			if err != nil {
				return nil
			}
		case <-tick.C:
			follow()
			for _, m := range s.allMoves() {
				if sent[m.id] == m.status+m.text || m.project != r.project() && r.query.Get("all-projects") != "true" {
					continue
				}
				sent[m.id] = m.status + m.text
				b, _ := json.Marshal(object{"type": "operation", "timestamp": time.Now(), "project": m.project, "location": m.host, "metadata": m.operation()})
				if wants("operation") && send(b) != nil {
					return nil
				}
				if m.status == "Success" && wants("lifecycle") { // Incus reports only a deletion and a creation, before the instance runs again
					b, _ = json.Marshal(object{"type": "lifecycle", "timestamp": time.Now(), "project": m.project, "location": m.host,
						"metadata": object{"action": "instance-updated", "source": m.resource}})
					if send(b) != nil {
						return nil
					}
				}
			}
		}
	}
}

func (m Member) follow(ctx context.Context, url string, out chan<- []byte) {
	conn, _, err := websocket.Dial(ctx, "ws://incus"+url, &websocket.DialOptions{HTTPClient: &http.Client{Transport: m.Transport}})
	if err != nil {
		return
	}
	defer func() { _ = conn.CloseNow() }()
	conn.SetReadLimit(maxEvent)
	for {
		kind, b, err := conn.Read(ctx)
		if err != nil {
			return
		}
		if kind != websocket.MessageText {
			continue
		}
		if e, err := decode[object](strings.NewReader(string(b))); err == nil {
			e["location"] = m.Name
			if md, ok := e["metadata"].(object); ok && e["type"] == "operation" {
				md["location"] = m.Name
			}
			b, _ = json.Marshal(e)
		}
		select {
		case out <- b:
		case <-ctx.Done():
			return
		}
	}
}
