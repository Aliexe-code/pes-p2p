//go:build !windows

package memscan

import "fmt"

// SnapshotProcess is Windows-only; pure Find/Narrow work anywhere.
func SnapshotProcess(name string) (base uintptr, data []byte, err error) {
	return 0, nil, fmt.Errorf("memory scan needs Windows where PES 2013 runs. Fix: run pescoop memscan on the gaming PC")
}
