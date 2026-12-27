// SPDX-License-Identifier: AGPL-3.0-or-later

package instances

import (
	"context"
	"errors"

	"hostweave/internal/cluster"
	"hostweave/internal/incus"
	"hostweave/internal/mesh"
)

// Record keeps changes for hosts that cannot make them now.
func (k *Keeper) Record(edits []mesh.Edit) error {
	k.Lock()
	defer k.Unlock()
	k.State.Record(edits)
	k.Save()
	k.Poke()
	if e := k.Err("save"); e != "" {
		return errors.New(e)
	}
	return nil
}

// catchUp makes the changes in the local Incus that this host has missed.
func (k *Keeper) catchUp() error {
	k.Lock()
	edits := k.State.Missed(k.Self)
	k.Unlock()
	if len(edits) == 0 {
		return nil
	}
	made, err := cluster.CatchUp(context.Background(), cluster.Member{ID: k.Self, Name: "here", Transport: incus.Local}, edits)
	k.Lock()
	defer k.Unlock()
	k.State.Made(made)
	k.Save()
	return err
}
