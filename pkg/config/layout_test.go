package config

import (
	"testing"

	ctlplfl "github.com/00pauln00/niova-mdsvc/controlplane/ctlplanefuncs/lib"
)

func TestParseLayout(t *testing.T) {
	for name, tc := range map[string]struct {
		params map[string]string
		want   Layout
		bad    bool
	}{
		"no parameters":     {want: Layout{ctlplfl.RMReplica, 1, 0}},
		"three copies":      {params: map[string]string{"redundancy": "replication", "dataBlocks": "3"}, want: Layout{ctlplfl.RMReplica, 3, 0}},
		"2+1":               {params: map[string]string{"redundancy": "ec-32k", "dataBlocks": "2", "parityBlocks": "1"}, want: Layout{ctlplfl.RMEC32K, 2, 1}},
		"8+2 with 128k":     {params: map[string]string{"redundancy": "ec-128k", "dataBlocks": "8", "parityBlocks": "2"}, want: Layout{ctlplfl.RMEC128K, 8, 2}},
		"unknown mode":      {params: map[string]string{"redundancy": "raid5"}, bad: true},
		"not a number":      {params: map[string]string{"dataBlocks": "two"}, bad: true},
		"negative":          {params: map[string]string{"dataBlocks": "-1"}, bad: true},
		"zero copies":       {params: map[string]string{"dataBlocks": "0"}, bad: true},
		"EC without parity": {params: map[string]string{"redundancy": "ec-32k", "dataBlocks": "2"}, bad: true},
		"EC without data":   {params: map[string]string{"redundancy": "ec-32k", "parityBlocks": "1"}, bad: true},
		"parity without EC": {params: map[string]string{"dataBlocks": "2", "parityBlocks": "1"}, bad: true},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := ParseLayout(tc.params)
			if (err != nil) != tc.bad || got != tc.want {
				t.Errorf("got %+v, %v", got, err)
			}
		})
	}
}
