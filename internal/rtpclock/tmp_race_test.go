package rtpclock

import "testing"

var tmpRaceShared int

func TestTmpForcedDataRace(t *testing.T) {
	done := make(chan struct{})
	go func() {
		tmpRaceShared = 1
		close(done)
	}()
	if tmpRaceShared > 1 {
		t.Log("unreachable")
	}
	<-done
}
