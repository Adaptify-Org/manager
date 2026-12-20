//go:build !linux && !darwin

package capacity

import "errors"

func probe() (Sample, error) { return Sample{}, errors.New("unsupported platform") }

func acquireSlot(string, int) (func(), string) { return nil, "capacity: unsupported platform" }
