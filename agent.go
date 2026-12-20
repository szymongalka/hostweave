// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"maps"
	"net"
	"net/http"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"
)

const socketPath = "/run/hostweave.sock"

type Agent struct {
	mu        sync.Mutex
	local     Local
	state     State
	status    map[int]Status
	seen      map[int]time.Time
	jobs      []Job
	errs      map[string]string
	saved     string
	started   time.Time
	told      string // co ostatnio wysłano pozostałym hostom
	toldAt    time.Time
	applied   int64 // wdrożona wersja konfiguracji dostępu
	netMu     sync.Mutex
	kick      chan struct{}
	clients   map[string]ClientStat
	acls      map[string]aclMark // używa ich tylko główna pętla
	aclsSaved map[string]aclMark
	api       http.Handler // endpointy gniazda, wspólne z panelem
	web       webServer    // używa go tylko główna pętla
}

// View to dane dla TUI i CLI; nie zawiera sekretów.
type View struct {
	Self   int
	State  State
	Status map[int]Status
	Age    map[int]int // sekundy od ostatniej wiadomości
}

type inviteResp struct{ Token string }
type joinReq struct{ Name, PubKey, Endpoint string }
type joinResp struct {
	Secret string
	Snap   Snapshot
}
type moveReq struct {
	Name, Project string
	From, To      int
}

func loadAgent() (*Agent, error) {
	a := &Agent{state: newState(), status: map[int]Status{}, seen: map[int]time.Time{}, started: time.Now(), errs: map[string]string{}, clients: map[string]ClientStat{}, acls: map[string]aclMark{}, kick: make(chan struct{}, 1)}
	if err := readJSON("local.json", &a.local); err != nil {
		return nil, fmt.Errorf("ten host nie należy jeszcze do sieci (hostweave init lub join): %w", err)
	}
	if err := readJSON("state.json", &a.state); err != nil {
		return nil, err
	}
	if err := readJSON("acls.json", &a.acls); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	return a, nil
}

func (a *Agent) setErr(kind string, err error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	msg := ""
	if err != nil {
		msg = kind + ": " + strings.ReplaceAll(err.Error(), "\n", "; ")
	}
	if a.errs[kind] != msg && msg != "" {
		log.Print(msg)
	}
	if msg == "" {
		delete(a.errs, kind)
	} else {
		a.errs[kind] = msg
	}
}

func (a *Agent) save() {
	b, _ := json.Marshal(a.state)
	if string(b) == a.saved {
		return
	}
	if err := writeJSON("state.json", a.state); err != nil {
		log.Print("zapis stanu: ", err)
		a.errs["zapis"] = "zapis stanu, zmiany nie przetrwają restartu: " + err.Error()
		return
	}
	delete(a.errs, "zapis")
	a.saved = string(b)
}

// snapshot zwraca głęboką kopię, bezpieczną do użycia bez blokady.
func (a *Agent) snapshot() Snapshot {
	a.mu.Lock()
	defer a.mu.Unlock()
	return Snapshot{a.state.clone(), maps.Clone(a.status)}
}

func (a *Agent) absorb(s Snapshot) {
	a.mu.Lock()
	defer a.mu.Unlock()
	old := a.saved
	a.state.merge(s.State)
	for id, st := range s.Status {
		if a.state.Hosts[id].Deleted {
			continue
		}
		if id == a.local.ID && a.status[id].Seq == 0 { // po restarcie: kto miał u nas klientów
			maps.Copy(a.clients, st.Clients)
		}
		if id != a.local.ID && st.Seq > a.status[id].Seq {
			a.status[id] = st
			a.seen[id] = time.Now()
		}
	}
	a.save()
	if a.saved != old {
		a.poke() // cudzą zmianę wdrażamy od razu
	}
}

func (a *Agent) network() {
	a.netMu.Lock()
	defer a.netMu.Unlock()
	a.settle()
	s := a.snapshot()
	a.setErr("sieć", ensureNetwork(a.local, s.State, s.Status))
	a.mu.Lock()
	if a.applied != lastPolicy {
		a.applied = lastPolicy
		a.poke() // pozostałe hosty czekają na to przy zatwierdzaniu
	}
	a.mu.Unlock()
}

// addresses pilnuje, by każda karta miała przypięty adres unikalny w całej sieci.
func (a *Agent) addresses() []Instance {
	insts, err := listInstances()
	a.setErr("incus", err)
	if err != nil {
		return nil // bez listy instancji nie wolno zwalniać żadnych adresów
	}
	self := a.local.ID
	type pin struct {
		in      Instance
		dev, ip string
	}
	var pins []pin
	mine := map[string]string{} // MAC -> adres
	a.mu.Lock()
	for i := range insts {
		for j := range insts[i].Nics {
			n := &insts[i].Nics[j]
			if n.MAC == "" {
				continue
			}
			ip := n.IP
			if ip == "" && n.Current != "" && a.state.freeFor(n.Current, n.MAC) {
				ip = n.Current
			}
			if ip == "" {
				ip = a.state.leaseOf(n.MAC, n.Network)
			}
			if ip == "" || poolOf(ip) != n.Network || !a.state.freeFor(ip, n.MAC) {
				old := ip
				if ip, err = a.state.alloc(n.Network, n.MAC); err != nil {
					log.Print(err)
					continue
				}
				if old != "" {
					log.Printf("%s: adres %s jest zajęty lub spoza puli, przydzielam %s", insts[i].Name, old, ip)
				}
			}
			l, had := a.state.Leases[ip]
			had = had && !l.Deleted && l.Key == n.MAC
			if had && l.Host != self && a.holds(l.Host, n.MAC) {
				mine[n.MAC] = ip // trwa przenoszenie: rezerwację trzyma jeszcze poprzedni host
				continue
			}
			if !had || l.Host != self || l.Name != insts[i].Name || l.Project != insts[i].Project {
				nl := Lease{IP: ip, Key: n.MAC, Name: insts[i].Name, Project: insts[i].Project, Host: self, Created: l.Created, Over: l.Over, Updated: stamp(l.Updated)}
				if !had {
					nl.Created, nl.Over = nl.Updated, l.Updated
				}
				a.state.Leases[ip] = nl
			}
			mine[n.MAC] = ip
			if n.IP != ip {
				pins = append(pins, pin{insts[i], n.Device, ip})
				n.IP = ip
			}
		}
	}
	for ip, l := range a.state.Leases {
		if l.Host == self && !l.Deleted && mine[l.Key] != ip {
			l.Deleted, l.Updated = true, stamp(l.Updated)
			a.state.Leases[ip] = l
		}
	}
	a.state.prune(time.Now())
	a.save()
	a.mu.Unlock()
	var perr error
	for _, p := range pins {
		if err := pinIP(p.in, p.dev, p.ip); err != nil {
			perr = errors.Join(perr, fmt.Errorf("%s: %w", p.in.Name, err))
		} else {
			log.Printf("%s: przypięto adres %s", p.in.Name, p.ip)
		}
	}
	a.setErr("adresy", perr)
	return insts
}

// holds mówi, czy świeży status hosta wciąż pokazuje kartę o tym MAC. Wymaga a.mu.
func (a *Agent) holds(host int, mac string) bool {
	if time.Since(a.seen[host]) > silence {
		return false
	}
	for _, in := range a.status[host].Instances {
		for _, n := range in.Nics {
			if n.MAC == mac {
				return true
			}
		}
	}
	return false
}

func (a *Agent) publish(insts []Instance) {
	peers, _ := wgPeers("wg0")
	st := Status{Endpoints: map[int]string{}, Paths: paths(), Instances: insts}
	a.mu.Lock()
	defer a.mu.Unlock()
	if insts == nil {
		st.Instances = a.status[a.local.ID].Instances
	}
	for id, h := range a.state.Hosts {
		if p, ok := peers[h.PubKey]; ok && p.fresh() {
			st.Endpoints[id] = p.endpoint
		}
	}
	a.jobs = slices.DeleteFunc(a.jobs, func(j Job) bool { return j.Done && time.Now().Unix()-j.Started > 3600 })
	st.Jobs = slices.Clone(a.jobs)
	st.Policy = a.applied
	st.Clients = maps.Clone(a.clients)
	for _, k := range slices.Sorted(maps.Keys(a.errs)) {
		st.Errors = append(st.Errors, a.errs[k])
	}
	st.Seq = stamp(a.status[a.local.ID].Seq)
	a.status[a.local.ID] = st
	a.seen[a.local.ID] = time.Now()
}

var meshHTTP = &http.Client{Timeout: 5 * time.Second}

// call rozmawia z agentem innego hosta.
func (a *Agent) call(addr, path string, in, out any) error {
	return meshCall(addr, a.local.Secret, path, in, out)
}

func meshCall(addr, secret, path string, in, out any) error {
	b, _ := json.Marshal(in)
	req, err := http.NewRequest("POST", fmt.Sprintf("http://%s:%d%s", addr, apiPort, path), bytes.NewReader(pack(b)))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", secret)
	req.Header.Set("Content-Encoding", "gzip")
	resp, err := meshHTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return errors.New(strings.TrimSpace(string(msg)))
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

func pack(b []byte) []byte {
	var out bytes.Buffer
	z := gzip.NewWriter(&out)
	_, _ = z.Write(b)
	_ = z.Close()
	return out.Bytes()
}

func (a *Agent) gossip() {
	s := a.snapshot()
	self, known := s.Status[a.local.ID]
	var wg sync.WaitGroup
	for _, h := range s.State.active() {
		if h.ID == a.local.ID {
			continue
		}
		addr := underlayIP(h.ID)
		if _, direct := self.Endpoints[h.ID]; known && !direct {
			addr = hostIP(h.ID) // droga przez inny host
		}
		wg.Go(func() {
			var r Snapshot
			if a.call(addr, "/sync", s, &r) == nil {
				a.absorb(r)
			}
		})
	}
	wg.Wait()
}

// news mówi, czy pozostałe hosty mają się o czymś dowiedzieć już teraz.
func (a *Agent) news() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	st := a.status[a.local.ID]
	st.Seq, st.Clients = 0, nil // zmieniają się bez przerwy, a przejście klienta zgłasza trackOnce
	b, _ := json.Marshal(st)
	now := a.saved + string(b)
	if now == a.told && time.Since(a.toldAt) < heartbeat {
		return false
	}
	a.told, a.toldAt = now, time.Now()
	return true
}

func (a *Agent) poke() {
	select {
	case a.kick <- struct{}{}:
	default:
	}
}

func (a *Agent) run() error {
	a.network()
	a.setErr("incus-konfiguracja", ensureIncus(a.local.ID, a.snapshot().State.Settings))
	if err := a.serve(); err != nil {
		return err
	}
	a.gossip() // najpierw poznajemy rezerwacje innych, potem przydzielamy własne
	go a.trackClients()
	tick, slow := time.NewTicker(4*time.Second), time.NewTicker(time.Minute)
	for {
		a.setErr("ACL", a.syncACLs())
		a.publish(a.addresses())
		if a.news() {
			a.gossip()
		}
		a.network()
		a.setErr("panel", a.web.sync(hostIP(a.local.ID), a.api))
		select {
		case <-tick.C:
		case <-a.kick:
		case <-slow.C:
			a.setErr("incus-konfiguracja", ensureIncus(a.local.ID, a.snapshot().State.Settings))
		}
	}
}

// --- zaproszenia i dołączanie

// netUp zestawia sieć z zapisanego stanu, zanim wystartuje Incus i agent.
func (a *Agent) netUp() error { return ensureNetwork(a.local, a.state, nil) }

func (a *Agent) invite() (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	me := a.state.Hosts[a.local.ID]
	if me.Endpoint == "" || me.Deleted {
		return "", errors.New("zaproszenie może wystawić tylko host publiczny")
	}
	id, err := a.state.freeID(me.ID)
	if err != nil {
		return "", err
	}
	priv, pub, err := genKey()
	if err != nil {
		return "", err
	}
	a.state.Hosts[id] = Host{ID: id, PubKey: pub, Pending: true, Inviter: me.ID, Expires: time.Now().Add(time.Hour).Unix(), Updated: stamp(a.state.Hosts[id].Updated)}
	a.save()
	a.poke()
	return encodeToken(Token{ID: id, Key: priv, Inviter: me.ID, InviterKey: me.PubKey, Endpoint: me.Endpoint}), nil
}

var nameRE = regexp.MustCompile(`^[a-zA-Z0-9]([a-zA-Z0-9.-]{0,38}[a-zA-Z0-9])?$`)

func (a *Agent) join(id int, r joinReq) (joinResp, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	h := a.state.Hosts[id]
	if !h.Pending && !h.Deleted && h.PubKey == r.PubKey { // nasza pierwsza odpowiedź nie dotarła
		return joinResp{a.local.Secret, Snapshot{a.state.clone(), nil}}, nil
	}
	if !h.Pending || h.Deleted || h.Inviter != a.local.ID || time.Now().Unix() > h.Expires {
		return joinResp{}, errors.New("zaproszenie jest nieważne lub zostało już użyte")
	}
	if !nameRE.MatchString(r.Name) {
		return joinResp{}, errors.New("niedozwolona nazwa hosta")
	}
	if err := validPeer(r.PubKey, r.Endpoint); err != nil {
		return joinResp{}, err
	}
	for _, o := range a.state.active() {
		if strings.EqualFold(o.Name, r.Name) {
			return joinResp{}, fmt.Errorf("nazwa %s jest już zajęta", r.Name)
		}
	}
	a.state.Hosts[id] = Host{ID: id, Name: r.Name, PubKey: r.PubKey, Endpoint: r.Endpoint, Updated: stamp(h.Updated)}
	a.save()
	time.AfterFunc(time.Second, a.poke) // odpowiedź musi wyjść, zanim zmienimy klucz
	return joinResp{a.local.Secret, Snapshot{a.state.clone(), nil}}, nil
}

func (a *Agent) removeHost(id int) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	h, ok := a.state.Hosts[id]
	if !ok || h.Deleted {
		return errors.New("nie ma takiego hosta")
	}
	if id == a.local.ID {
		return errors.New("nie można usunąć hosta, na którym działa to polecenie")
	}
	if h.Endpoint != "" && len(a.state.publicHosts()) == 1 {
		return errLastPublic
	}
	h.Deleted, h.Updated = true, stamp(h.Updated)
	a.state.Hosts[id] = h
	for ip, l := range a.state.Leases {
		if l.Host == id && !l.Deleted {
			l.Deleted, l.Updated = true, stamp(l.Updated)
			a.state.Leases[ip] = l
		}
	}
	a.state.Access.dropHost(id)
	delete(a.status, id)
	a.save()
	a.poke()
	return nil
}

// --- przenoszenie instancji

func (a *Agent) setJob(j Job) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if i := slices.IndexFunc(a.jobs, func(x Job) bool { return x.ID == j.ID }); i >= 0 {
		a.jobs[i] = j
	} else {
		a.jobs = append(a.jobs, j)
	}
	if st, ok := a.status[a.local.ID]; ok { // widoczne od razu, bez czekania na kolejny obieg
		st.Jobs, st.Seq = slices.Clone(a.jobs), stamp(st.Seq)
		a.status[a.local.ID] = st
	}
}

func (a *Agent) move(r moveReq) (Job, error) {
	s := a.snapshot()
	dst, ok := s.State.Hosts[r.To]
	if !ok || dst.Deleted || dst.Pending {
		return Job{}, errors.New("nie ma takiego hosta docelowego")
	}
	if r.From == r.To {
		return Job{}, errors.New("instancja już jest na tym hoście")
	}
	if r.From != a.local.ID {
		var j Job
		err := a.call(hostIP(r.From), "/move", r, &j)
		return j, err
	}
	i := slices.IndexFunc(s.Status[a.local.ID].Instances, func(x Instance) bool { return x.Name == r.Name && x.Project == r.Project })
	if i < 0 {
		return Job{}, errors.New("nie ma takiej instancji na tym hoście")
	}
	in := s.Status[a.local.ID].Instances[i]
	if slices.ContainsFunc(s.Status[r.To].Instances, func(x Instance) bool { return x.Name == r.Name && x.Project == r.Project }) {
		return Job{}, fmt.Errorf("na hoście %s jest już instancja o nazwie %s", dst.Name, r.Name)
	}
	a.mu.Lock()
	for _, j := range a.jobs {
		if !j.Done && strings.HasPrefix(j.ID, r.Project+"/"+r.Name+"@") {
			a.mu.Unlock()
			return Job{}, errors.New("ta instancja jest już przenoszona")
		}
	}
	now := time.Now()
	job := Job{ID: fmt.Sprintf("%s/%s@%d", r.Project, r.Name, now.UnixNano()), Text: r.Name + " → " + dst.Name + ": przygotowanie", Started: now.Unix()}
	a.jobs = append(a.jobs, job)
	a.mu.Unlock()
	started := job // gorutyna niżej zmienia job
	go func() {
		step := func(t string) { job.Text = r.Name + " → " + dst.Name + ": " + t; a.setJob(job) }
		err := a.doMove(in, dst, step)
		job.Done, job.Error = true, err != nil
		if err != nil {
			step("błąd: " + err.Error())
		} else {
			step(fmt.Sprintf("gotowe w %.0f s", time.Since(now).Seconds()))
		}
		log.Print(job.Text)
		a.poke()
	}()
	return started, nil
}

func (a *Agent) doMove(in Instance, dst Host, step func(string)) error {
	// Opublikowany status może być sprzed kilku sekund, a od niego zależy ponowne uruchomienie.
	live, err := listInstances()
	if err != nil {
		return err
	}
	i := slices.IndexFunc(live, func(x Instance) bool { return x.Name == in.Name && x.Project == in.Project })
	if i < 0 {
		return errors.New("instancji nie ma już na tym hoście")
	}
	in = live[i]
	for _, n := range in.Nics {
		if n.IP == "" {
			return errors.New("instancja nie ma jeszcze przypiętego adresu, spróbuj za chwilę")
		}
	}
	remote := fmt.Sprintf("hostweave-h%d", dst.ID)
	if err := a.ensureRemote(remote, dst.ID); err != nil {
		return err
	}
	running := in.Status == "Running"
	if running {
		step("zatrzymywanie")
		if _, err := runIn(2*time.Minute, "", "incus", "stop", in.Name, "--project", in.Project, "--timeout", "90"); err != nil {
			return fmt.Errorf("instancja nie dała się zatrzymać: %w", err)
		}
	}
	step("kopiowanie danych")
	if _, err := runIn(24*time.Hour, "", "incus", "move", in.Name, remote+":"+in.Name, "--project", in.Project, "--target-project", in.Project); err != nil {
		if running {
			if _, e := runIn(2*time.Minute, "", "incus", "start", in.Name, "--project", in.Project); e != nil {
				return fmt.Errorf("%w; ponowne uruchomienie na starym hoście też się nie udało: %v", err, e)
			}
			return fmt.Errorf("%w (instancja działa dalej na starym hoście)", err)
		}
		return err
	}
	if running {
		step("uruchamianie")
		if _, err := runIn(2*time.Minute, "", "incus", "start", remote+":"+in.Name, "--project", in.Project); err != nil {
			return fmt.Errorf("przeniesiono, ale nie udało się uruchomić: %w", err)
		}
	}
	return nil
}

func (a *Agent) ensureRemote(remote string, id int) error {
	if _, err := run("incus", "query", remote+":/1.0/instances"); err == nil {
		return nil
	}
	_, _ = run("incus", "remote", "remove", remote)
	var token string
	if err := a.call(hostIP(id), "/trust", nil, &token); err != nil {
		return fmt.Errorf("host docelowy nie odpowiada: %w", err)
	}
	_, err := runIn(time.Minute, "", "incus", "remote", "add", remote, token)
	return err
}

func (a *Agent) trustToken(from int) (string, error) {
	out, err := run("incus", "config", "trust", "add", fmt.Sprintf("hostweave-h%d-%d", from, time.Now().Unix()), "-q")
	if err != nil {
		return "", err
	}
	f := strings.Fields(out)
	if len(f) == 0 {
		return "", errors.New("incus nie zwrócił tokenu")
	}
	return f[len(f)-1], nil
}

// --- API

func reply(w http.ResponseWriter, v any, err error) {
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func decode[T any](w http.ResponseWriter, r *http.Request) (T, bool) {
	const limit = 64 << 20 // także po rozpakowaniu
	var v T
	body := http.MaxBytesReader(w, r.Body, limit)
	if r.Header.Get("Content-Encoding") == "gzip" {
		z, err := gzip.NewReader(body)
		if err != nil {
			http.Error(w, "nieprawidłowe dane", http.StatusBadRequest)
			return v, false
		}
		body = http.MaxBytesReader(w, z, limit)
	}
	if err := json.NewDecoder(body).Decode(&v); err != nil {
		http.Error(w, "nieprawidłowe dane", http.StatusBadRequest)
		return v, false
	}
	return v, true
}

// handle obsługuje żądanie funkcją, której wystarcza jego treść.
func handle[Q, R any](f func(Q) (R, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if q, ok := decode[Q](w, r); ok {
			v, err := f(q)
			reply(w, v, err)
		}
	}
}

func remoteID(r *http.Request) int {
	host, _, _ := net.SplitHostPort(r.RemoteAddr)
	for id := 1; id <= maxHosts; id++ {
		if host == hostIP(id) || host == underlayIP(id) {
			return id
		}
	}
	return 0
}

// peer wpuszcza tylko agentów: adres źródłowy gwarantuje klucz WireGuard, dodatkowo sprawdzamy sekret.
func (a *Agent) peer(h func(int, http.ResponseWriter, *http.Request)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := remoteID(r)
		a.mu.Lock()
		p, ok := a.state.Hosts[id]
		a.mu.Unlock()
		if !ok || p.Deleted || p.Pending || subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte(a.local.Secret)) != 1 {
			http.Error(w, "brak dostępu", http.StatusForbidden)
			return
		}
		h(id, w, r)
	}
}

func (a *Agent) serve() error {
	mesh := http.NewServeMux()
	mesh.HandleFunc("POST /join", func(w http.ResponseWriter, r *http.Request) {
		if q, ok := decode[joinReq](w, r); ok {
			v, err := a.join(remoteID(r), q)
			reply(w, v, err)
		}
	})
	mesh.HandleFunc("POST /sync", a.peer(func(_ int, w http.ResponseWriter, r *http.Request) {
		if s, ok := decode[Snapshot](w, r); ok {
			a.absorb(s)
			b, _ := json.Marshal(a.snapshot())
			w.Header().Set("Content-Encoding", "gzip") // klient HTTP w Go rozpakowuje sam
			_, _ = w.Write(pack(b))
		}
	}))
	mesh.HandleFunc("POST /move", a.peer(func(_ int, w http.ResponseWriter, r *http.Request) {
		if q, ok := decode[moveReq](w, r); ok {
			if q.From != a.local.ID {
				reply(w, nil, errors.New("instancji nie ma na tym hoście"))
				return
			}
			j, err := a.move(q)
			reply(w, j, err)
		}
	}))
	mesh.HandleFunc("POST /trust", a.peer(func(id int, w http.ResponseWriter, _ *http.Request) {
		t, err := a.trustToken(id)
		reply(w, t, err)
	}))
	mesh.HandleFunc("POST /invite", a.peer(func(_ int, w http.ResponseWriter, _ *http.Request) {
		t, err := a.invite()
		reply(w, inviteResp{t}, err)
	}))

	loc := http.NewServeMux()
	loc.HandleFunc("GET /view", func(w http.ResponseWriter, _ *http.Request) {
		s := a.snapshot()
		v := View{Self: a.local.ID, State: s.State, Status: s.Status, Age: map[int]int{}}
		a.mu.Lock()
		for id, t := range a.seen {
			v.Age[id] = int(time.Since(t).Seconds())
		}
		a.mu.Unlock()
		reply(w, v, nil)
	})
	loc.HandleFunc("POST /invite", func(w http.ResponseWriter, _ *http.Request) {
		t, err := a.invite()
		if err != nil { // ten host jest za NAT: prosimy pierwszy dostępny publiczny
			s := a.snapshot()
			for _, h := range s.State.active() {
				var v inviteResp
				if h.Endpoint != "" && h.ID != a.local.ID && a.call(hostIP(h.ID), "/invite", nil, &v) == nil {
					t, err = v.Token, nil
					break
				}
			}
		}
		reply(w, inviteResp{t}, err)
	})
	loc.HandleFunc("POST /move", handle(a.move))
	loc.HandleFunc("POST /client", handle(a.client))
	loc.HandleFunc("POST /policy", handle(a.policy))
	loc.HandleFunc("POST /remove", handle(func(id int) (bool, error) { return true, a.removeHost(id) }))
	loc.HandleFunc("POST /dns", handle(func(s Settings) (bool, error) { return true, a.setDNS(s) }))
	loc.HandleFunc("POST /endpoint", handle(func(s string) (bool, error) { return true, a.setEndpoint(s) }))
	a.api = loc
	for _, ip := range []string{underlayIP(a.local.ID), hostIP(a.local.ID)} {
		tl, err := net.Listen("tcp4", fmt.Sprintf("%s:%d", ip, apiPort))
		if err != nil {
			return err
		}
		go func() { log.Fatal(newServer(mesh).Serve(tl)) }()
	}
	// Gniazdo na końcu: drugi agent odpada wyżej na zajętym porcie i nie zabierze go pierwszemu.
	_ = os.Remove(socketPath)
	old := syscall.Umask(0o177) // gniazdo od początku tylko dla roota
	ul, err := net.Listen("unix", socketPath)
	syscall.Umask(old)
	if err != nil {
		return err
	}
	go func() { log.Fatal(newServer(loc).Serve(ul)) }()
	return nil
}

func newServer(h http.Handler) *http.Server {
	return &http.Server{Handler: h, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 30 * time.Second, IdleTimeout: time.Minute}
}

// localCall rozmawia z agentem na tym samym hoście.
func localCall(method, path string, in, out any) error {
	c := &http.Client{Timeout: 30 * time.Second, Transport: &http.Transport{DisableKeepAlives: true, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", socketPath)
	}}}
	b, _ := json.Marshal(in)
	req, _ := http.NewRequest(method, "http://hostweave"+path, bytes.NewReader(b))
	resp, err := c.Do(req)
	if err != nil {
		return fmt.Errorf("agent nie odpowiada (systemctl status hostweave): %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		msg, _ := io.ReadAll(resp.Body)
		return errors.New(strings.TrimSpace(string(msg)))
	}
	return json.NewDecoder(resp.Body).Decode(out)
}
