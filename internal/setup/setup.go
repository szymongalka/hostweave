// SPDX-License-Identifier: AGPL-3.0-or-later

// Package setup dołącza host do sieci, aktualizuje program i odłącza host.
package setup

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"

	"hostweave/internal/agent"
	"hostweave/internal/api"
	"hostweave/internal/mesh"
	"hostweave/internal/network"
	"hostweave/internal/system"
)

// Leave usuwa Hostweave z tego hosta. Sieci Incusa zostają, bo korzystają z nich instancje.
func Leave() error {
	if os.Geteuid() != 0 {
		return errors.New("uruchom jako root")
	}
	var err error
	if system.Exists("/etc/systemd/system/hostweave.service") {
		_, err = system.Run("systemctl", "disable", "--now", "hostweave", "hostweave-net")
	}
	links, _ := net.Interfaces()
	for _, l := range links {
		if l.Name == "wg0" || l.Name == network.ClientDev || l.Name == "mesh0" || strings.HasPrefix(l.Name, "gre-h") {
			_, e := system.Run("ip", "link", "del", l.Name)
			err = errors.Join(err, e)
		}
	}
	_, e := system.Run("nft", "destroy", "table", "inet", "hostweave")
	err = errors.Join(err, e)
	if bak := network.BirdLink + ".przed-hostweave"; system.Exists(bak) {
		err = errors.Join(err, os.Rename(bak, network.BirdLink))
		_, _ = system.Run("birdc", "configure")
	}
	err = errors.Join(err, os.RemoveAll(system.StateDir))
	if _, e := system.Run("sync"); errors.Join(err, e) != nil { // klucze nie mogą wrócić po utracie zasilania
		return errors.Join(err, e)
	}
	fmt.Println("Ten host nie należy już do sieci. Jeśli jest nadal na liście, wykonaj na innym: hostweave remove NAZWA")
	return nil
}

func Upgrade() error {
	if _, err := agent.Load(); err != nil {
		return err
	}
	if err := installServices(); err != nil {
		return err
	}
	fmt.Println("Zaktualizowano.")
	return nil
}

func prepare(name string) error {
	if _, err := os.Stat(system.StateDir + "/local.json"); err == nil {
		return errors.New("ten host już należy do sieci; przerwaną instalację dokończy ./hostweave upgrade")
	}
	if !mesh.NameRE.MatchString(name) {
		return errors.New("nazwa może zawierać litery bez polskich znaków, cyfry, kropkę i myślnik")
	}
	return preflight()
}

func Init(name, endpoint string) error {
	ep, err := mesh.NormEndpoint(endpoint)
	if err != nil {
		return err
	}
	if ep == "" {
		return errors.New("pierwszy host musi mieć publiczny adres (--endpoint)")
	}
	if err := prepare(name); err != nil {
		return err
	}
	priv, pub, err := network.GenKey()
	if err != nil {
		return err
	}
	secret := make([]byte, 32)
	if _, err := rand.Read(secret); err != nil {
		return err
	}
	st := mesh.NewState()
	st.Hosts[1] = mesh.Host{ID: 1, Name: name, PubKey: pub, Endpoint: ep, Updated: mesh.Stamp(0)}
	return finish(network.Local{ID: 1, PrivateKey: priv, Secret: hex.EncodeToString(secret)}, st)
}

func finish(l network.Local, st mesh.State) error {
	for _, f := range []string{"acls.json", "web.json"} { // pozostałości po poprzedniej sieci
		_ = os.Remove(filepath.Join(system.StateDir, f))
	}
	if err := system.WriteJSON("state.json", st); err != nil {
		return err
	}
	if err := system.WriteJSON("local.json", l); err != nil {
		return err
	}
	_ = os.Remove(filepath.Join(system.StateDir, "join.json"))
	if err := installServices(); err != nil {
		return fmt.Errorf("host należy już do sieci, ale usługi nie ruszyły: %w\nUsuń przyczynę i wykonaj: systemctl restart hostweave-net bird hostweave", err)
	}
	fmt.Printf("Gotowe. Ten host to %s (%s).\n", st.Hosts[l.ID].Name, mesh.HostIP(l.ID))
	return nil
}

// joinKey zapamiętuje klucz do końca dołączania. Gdy zapraszający już nas przyjął, a odpowiedź zginęła,
// ponowienie z tym samym tokenem dokończy sprawę. Inny token to inny host, więc dostaje nowy klucz.
func joinKey(t mesh.Token) (priv, pub string, err error) {
	var last struct{ Token, Private, Public string }
	if system.ReadJSON("join.json", &last) == nil && last.Token == t.Key {
		return last.Private, last.Public, nil
	}
	if priv, pub, err = network.GenKey(); err != nil {
		return "", "", err
	}
	last.Token, last.Private, last.Public = t.Key, priv, pub
	return priv, pub, system.WriteJSON("join.json", last)
}

func Join(token, name, endpoint string) (err error) {
	t, err := mesh.DecodeToken(token)
	if err != nil {
		return err
	}
	ep, err := mesh.NormEndpoint(endpoint)
	if err != nil {
		return err
	}
	if system.Exists(filepath.Join(system.StateDir, "join.json")) { // poprzednią próbę przerwano w trakcie rozmowy
		if out, _ := system.Run("ip", "-4", "-o", "addr", "show", "dev", "wg0"); strings.Contains(out, " 169.254.0.") {
			_, _ = system.Run("ip", "link", "del", "wg0")
		}
	}
	if err := prepare(name); err != nil {
		return err
	}
	priv, pub, err := joinKey(t)
	if err != nil {
		return err
	}
	// Rozmowa o dołączeniu idzie już przez WireGuard, na jednorazowym kluczu z tokenu.
	defer func() {
		if err != nil {
			_, _ = system.Run("ip", "link", "del", "wg0")
		}
	}()
	if err = network.EnsureWG(t.ID, t.Key); err != nil { // tworzy wg0
		return err
	}
	if err = network.EnsurePeer(t.Inviter, t.InviterKey, t.Endpoint, network.Peer{}); err != nil {
		return err
	}
	var r api.JoinResp
	for i := range 8 {
		// Gdy zapraszający nas przyjął, ale odpowiedź zginęła, zna już tylko docelowy klucz.
		if i > 0 {
			if err = network.EnsureWG(t.ID, []string{t.Key, priv}[i%2]); err != nil {
				return err
			}
		}
		if err = api.Peer(mesh.UnderlayIP(t.Inviter), "", "/join", api.JoinReq{Name: name, PubKey: pub, Endpoint: ep}, &r); err == nil {
			break
		}
		if !strings.Contains(err.Error(), "http") {
			return err // odpowiedź odmowna, ponawianie nic nie da
		}
		time.Sleep(time.Second)
	}
	if err != nil {
		return fmt.Errorf("host zapraszający %s nie odpowiada albo zaproszenie wygasło lub zostało już użyte: %w", t.Endpoint, err)
	}
	st := mesh.NewState()
	st.Merge(r.Snap.State)
	if err = network.EnsureWG(t.ID, priv); err != nil {
		return err
	}
	return finish(network.Local{ID: t.ID, PrivateKey: priv, Secret: r.Secret}, st)
}
