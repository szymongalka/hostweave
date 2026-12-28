// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"encoding/json"
	"fmt"
	"os"
	"text/tabwriter"

	"hostweave/internal/api"
	"hostweave/internal/i18n"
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
	fmt.Fprintln(w, i18n.T("HOST\tADDRESS\tPATH\tINSTANCES\tLAST SEEN\tVERSION"))
	for _, h := range v.State.Active() {

		fmt.Fprintf(w, "%s\t%s\t%s\t%d\t%s\t%s\n", h.Name, mesh.HostIP(h.ID), i18n.Text(v.PathText(h.ID)), len(v.Status[h.ID].Instances), i18n.Text(v.LastSeen(h.ID)), v.Status[h.ID].Version)
	}
	fmt.Fprintln(w, "\n"+i18n.T("INSTANCE\tHOST\tSTATE\tADDRESS\tNOTES"))
	for _, r := range v.Rows() {
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", r.Label(), v.State.Hosts[r.Host].Name, i18n.Text(v.InstanceState(r)), r.IPs(), i18n.Text(r.Note()))
	}
	_ = w.Flush()
	for _, h := range v.State.Active() {
		for _, e := range v.Status[h.ID].Errors {
			fmt.Printf("! %s: %s\n", h.Name, i18n.Text(e))
		}
	}
	if v.Mixed() {
		fmt.Println("! " + i18n.T("Hosts run different versions of the program. Install the newest one on each of them: ./hostweave upgrade"))
	}
	if left := v.TrialLeft(); left > 0 {
		fmt.Println("! " + i18n.T("The access change will be reverted in %d s. To keep it: hostweave confirm", left))
	}
	return nil
}
