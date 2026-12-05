//go:build !linux

package program

import "fmt"

func applyWorkerLimits() (map[string]uint64, bool, error) {
	return nil, false, fmt.Errorf("rlimits are not applied on this OS")
}

func burnCPU() {}
