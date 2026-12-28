// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"fmt"

	"hostweave/internal/api"
	"hostweave/internal/i18n"
	"hostweave/internal/mesh"
)

func cmdRemove(name string) error {
	v, err := api.View()
	if err != nil {
		return err
	}
	id, err := v.HostByName(name)
	if err != nil {
		return err
	}
	var ok bool
	if err := api.Local("POST", "/remove", id, &ok); err != nil {
		return err
	}
	fmt.Println(i18n.T("Removed host %s", v.State.Hosts[id].Name))
	fmt.Println(i18n.T("To remove its keys and services, run on it: hostweave leave"))
	return nil
}

func cmdEndpoint(address string) error {
	var ok bool
	if err := api.Local("POST", "/endpoint", address, &ok); err != nil {
		return err
	}
	fmt.Println(endpointText(address))
	return nil
}

// endpointText shows the address the way it was saved: with the port and in lowercase.
func endpointText(address string) string {
	if address == "none" {
		return i18n.T("This host no longer has a public address.")
	}
	ep, _ := mesh.NormEndpoint(address) // the agent has already accepted it
	return i18n.T("The public address of this host is now %s.", ep)
}
