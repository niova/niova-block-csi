package config

import (
	"fmt"
	"strconv"

	ctlplfl "github.com/00pauln00/niova-mdsvc/controlplane/ctlplanefuncs/lib"
	"github.com/niova-block-csi/pkg/types"
)

// Layout is how a volume's chunks are protected.
type Layout struct {
	Redundancy   ctlplfl.RedundancyMode
	DataBlocks   uint8 // the number of copies with replication
	ParityBlocks uint8
}

var redundancyModes = map[string]ctlplfl.RedundancyMode{
	"":            ctlplfl.RMReplica,
	"replication": ctlplfl.RMReplica,
	"ec-32k":      ctlplfl.RMEC32K,
	"ec-64k":      ctlplfl.RMEC64K,
	"ec-128k":     ctlplfl.RMEC128K,
}

// ParseLayout reads the layout from storage class parameters. Without any, a
// volume has one copy.
func ParseLayout(params map[string]string) (Layout, error) {
	mode, ok := redundancyModes[params[types.Redundancy]]
	if !ok {
		return Layout{}, fmt.Errorf("%s %q: want replication, ec-32k, ec-64k or ec-128k", types.Redundancy, params[types.Redundancy])
	}
	l := Layout{Redundancy: mode, DataBlocks: 1}
	for key, dst := range map[string]*uint8{types.DataBlocks: &l.DataBlocks, types.ParityBlocks: &l.ParityBlocks} {
		if params[key] == "" {
			continue
		}
		n, err := strconv.ParseUint(params[key], 10, 8)
		if err != nil {
			return Layout{}, fmt.Errorf("%s %q: %w", key, params[key], err)
		}
		*dst = uint8(n)
	}
	switch {
	case l.DataBlocks == 0:
		return Layout{}, fmt.Errorf("%s must be at least 1", types.DataBlocks)
	case mode.IsEC() && (l.DataBlocks < 2 || l.ParityBlocks == 0):
		return Layout{}, fmt.Errorf("erasure coding needs %s of 2 or more and %s of 1 or more", types.DataBlocks, types.ParityBlocks)
	case !mode.IsEC() && l.ParityBlocks != 0:
		return Layout{}, fmt.Errorf("%s needs erasure coding", types.ParityBlocks)
	}
	return l, nil
}
