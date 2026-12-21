// SPDX-License-Identifier: AGPL-3.0-or-later

package agent

import (
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"
	"time"

	"hostweave/internal/api"
	"hostweave/internal/incus"
	"hostweave/internal/mesh"
	"hostweave/internal/system"
)

func (a *Agent) setJob(j mesh.Job) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if i := slices.IndexFunc(a.jobs, func(x mesh.Job) bool { return x.ID == j.ID }); i >= 0 {
		a.jobs[i] = j
	} else {
		a.jobs = append(a.jobs, j)
	}
	if st, ok := a.status[a.Local.ID]; ok { // widoczne od razu, bez czekania na kolejny obieg
		st.Jobs, st.Seq = slices.Clone(a.jobs), mesh.Stamp(st.Seq)
		a.status[a.Local.ID] = st
	}
}

func (a *Agent) move(r api.MoveReq) (mesh.Job, error) {
	s := a.snapshot()
	dst, ok := s.State.Hosts[r.To]
	if !ok || dst.Deleted || dst.Pending {
		return mesh.Job{}, errors.New("nie ma takiego hosta docelowego")
	}
	if r.From == r.To {
		return mesh.Job{}, errors.New("instancja już jest na tym hoście")
	}
	if r.From != a.Local.ID {
		var j mesh.Job
		err := a.call(mesh.HostIP(r.From), "/move", r, &j)
		return j, err
	}
	i := slices.IndexFunc(s.Status[a.Local.ID].Instances, func(x mesh.Instance) bool { return x.Name == r.Name && x.Project == r.Project })
	if i < 0 {
		return mesh.Job{}, errors.New("nie ma takiej instancji na tym hoście")
	}
	in := s.Status[a.Local.ID].Instances[i]
	if slices.ContainsFunc(s.Status[r.To].Instances, func(x mesh.Instance) bool { return x.Name == r.Name && x.Project == r.Project }) {
		return mesh.Job{}, fmt.Errorf("na hoście %s jest już instancja o nazwie %s", dst.Name, r.Name)
	}
	a.mu.Lock()
	for _, j := range a.jobs {
		if !j.Done && strings.HasPrefix(j.ID, r.Project+"/"+r.Name+"@") {
			a.mu.Unlock()
			return mesh.Job{}, errors.New("ta instancja jest już przenoszona")
		}
	}
	now := time.Now()
	job := mesh.Job{ID: fmt.Sprintf("%s/%s@%d", r.Project, r.Name, now.UnixNano()), Text: r.Name + " → " + dst.Name + ": przygotowanie", Started: now.Unix()}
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

func (a *Agent) doMove(in mesh.Instance, dst mesh.Host, step func(string)) error {
	// Opublikowany status może być sprzed kilku sekund, a od niego zależy ponowne uruchomienie.
	live, err := incus.Instances()
	if err != nil {
		return err
	}
	i := slices.IndexFunc(live, func(x mesh.Instance) bool { return x.Name == in.Name && x.Project == in.Project })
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
		if _, err := system.RunIn(2*time.Minute, "", "incus", "stop", in.Name, "--project", in.Project, "--timeout", "90"); err != nil {
			return fmt.Errorf("instancja nie dała się zatrzymać: %w", err)
		}
	}
	step("kopiowanie danych")
	if _, err := system.RunIn(24*time.Hour, "", "incus", "move", in.Name, remote+":"+in.Name, "--project", in.Project, "--target-project", in.Project); err != nil {
		if running {
			if _, e := system.RunIn(2*time.Minute, "", "incus", "start", in.Name, "--project", in.Project); e != nil {
				return fmt.Errorf("%w; ponowne uruchomienie na starym hoście też się nie udało: %v", err, e)
			}
			return fmt.Errorf("%w (instancja działa dalej na starym hoście)", err)
		}
		return err
	}
	if running {
		step("uruchamianie")
		if _, err := system.RunIn(2*time.Minute, "", "incus", "start", remote+":"+in.Name, "--project", in.Project); err != nil {
			return fmt.Errorf("przeniesiono, ale nie udało się uruchomić: %w", err)
		}
	}
	return nil
}

func (a *Agent) ensureRemote(remote string, id int) error {
	if _, err := system.Run("incus", "query", remote+":/1.0/instances"); err == nil {
		return nil
	}
	_, _ = system.Run("incus", "remote", "remove", remote)
	var token string
	if err := a.call(mesh.HostIP(id), "/trust", nil, &token); err != nil {
		return fmt.Errorf("host docelowy nie odpowiada: %w", err)
	}
	_, err := system.RunIn(time.Minute, "", "incus", "remote", "add", remote, token)
	return err
}

func (a *Agent) trustToken(from int) (string, error) {
	out, err := system.Run("incus", "config", "trust", "add", fmt.Sprintf("hostweave-h%d-%d", from, time.Now().Unix()), "-q")
	if err != nil {
		return "", err
	}
	f := strings.Fields(out)
	if len(f) == 0 {
		return "", errors.New("incus nie zwrócił tokenu")
	}
	return f[len(f)-1], nil
}
