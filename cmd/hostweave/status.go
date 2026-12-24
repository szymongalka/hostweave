// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"encoding/json"
	"fmt"
	"os"
	"text/tabwriter"

	"hostweave/internal/api"
	"hostweave/internal/mesh"
)

func newTable() *tabwriter.Writer { return tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0) }

func cmdStatus(asJSON bool) error {
	v, err := api.View()
	if err != nil {
		return err
	}
	if asJSON {
		return json.NewEncoder(os.Stdout).Encode(v)
	}
	w := newTable()
	fmt.Fprintln(w, "HOST\tADRES\tTRASA\tINSTANCJE\tWIDZIANY\tWERSJA")
	for _, h := range v.State.Active() {
		age := "nigdy"
		if a, ok := v.Age[h.ID]; ok {
			age = fmt.Sprintf("%d s temu", a)
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%d\t%s\t%s\n", h.Name, mesh.HostIP(h.ID), v.PathText(h.ID), len(v.Status[h.ID].Instances), age, v.Status[h.ID].Version)
	}
	fmt.Fprintln(w, "\nINSTANCJA\tHOST\tSTAN\tADRES\tUWAGI")
	for _, r := range v.Rows() {
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", r.Label(), v.State.Hosts[r.Host].Name, r.In.Status, r.IPs(), r.Note())
	}
	_ = w.Flush()
	for _, h := range v.State.Active() {
		for _, e := range v.Status[h.ID].Errors {
			fmt.Printf("! %s: %s\n", h.Name, e)
		}
	}
	if v.Mixed() {
		fmt.Println("! Hosty mają różne wersje programu. Zaktualizuj pozostałe: ./hostweave upgrade")
	}
	if left := v.TrialLeft(); left > 0 {
		fmt.Printf("! Zmiana dostępu cofnie się za %d s. Aby ją zostawić: hostweave confirm\n", left)
	}
	return nil
}
