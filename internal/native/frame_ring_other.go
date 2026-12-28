//go:build !linux

package native

import "errors"

func newSHMRing() (*shmRing, error) {
	return nil, errors.New("shared-memory video ring requires linux")
}

func (r *shmRing) destroy() {}
