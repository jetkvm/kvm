package adaptivebitrate

import (
	"encoding/csv"
	"errors"
	"io"
	"os"
	"strconv"
	"testing"
)

type replayScore struct {
	seconds, belowHalf float64
	evaluations, agree int
	cuts, restores     int
}

var replayColumns = []string{
	"peerConnected", "generation", "videoTargetBitrate", "videoBitrateCeiling",
	"videoBitrateStepMs", "videoBitrateStepBytes", "videoBitrateStepStalls",
	"videoBitrateStepRemb", "videoBitrateStepReports", "videoBitrateStepDecreases",
	"videoBitrateStepLost", "videoBitrateStepSequence", "videoBitrateStepLossReports",
	"videoBitrateStepSlotDrops",
}

func replay(t *testing.T, path string) (recorded, replayed replayScore) {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	r := csv.NewReader(f)
	r.FieldsPerRecord = -1
	header, err := r.Read()
	if err != nil {
		t.Fatal(err)
	}
	index := map[string]int{}
	for i, name := range header {
		index[name] = i
	}
	for _, name := range replayColumns {
		if _, ok := index[name]; !ok {
			t.Fatalf("%s: no column %s", path, name)
		}
	}
	var c Controller
	var lastGeneration, lastRecorded, lastReplayed uint32
	lastStep := int64(-1)
	active := false
	for {
		row, err := r.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if len(row) != len(header) {
			continue
		}
		number := func(name string) uint64 {
			v, err := strconv.ParseInt(row[index[name]], 10, 64)
			if err != nil {
				t.Fatalf("%s: %s %q: %v", path, name, row[index[name]], err)
			}
			return uint64(v)
		}
		generation := uint32(number("generation"))
		target := uint32(number("videoTargetBitrate"))
		ceiling := uint32(number("videoBitrateCeiling"))
		step := int64(number("videoBitrateStepMs"))
		if row[index["peerConnected"]] != "true" || ceiling == 0 || step == 0 {
			active = false
			continue
		}
		if !active || generation != lastGeneration {
			c = Controller{}
			active = true
			lastStep = -1
		}
		lastGeneration = generation
		if step == lastStep {
			continue
		}
		c.remb = uint32(number("videoBitrateStepRemb"))
		c.rembReports = uint32(number("videoBitrateStepReports"))
		c.rembDecreases = uint32(number("videoBitrateStepDecreases"))
		c.rembMS = step
		if lossReports := uint32(number("videoBitrateStepLossReports")); lossReports != c.lossReports {
			c.Loss(int32(number("videoBitrateStepLost")), uint32(number("videoBitrateStepSequence")))
			c.lossReports = lossReports
		}
		cutsBefore, restoresBefore := c.decisions[Cut], c.decisions[Restore]
		out := c.Step(ceiling, number("videoBitrateStepBytes"), number("videoBitrateStepStalls"),
			number("videoBitrateStepSlotDrops"), step)
		replayed.cuts += int(c.decisions[Cut] - cutsBefore)
		replayed.restores += int(c.decisions[Restore] - restoresBefore)
		replayed.evaluations++
		if out == target {
			replayed.agree++
		}
		if lastStep >= 0 {
			dt := float64(step-lastStep) / 1000
			recorded.seconds += dt
			replayed.seconds += dt
			if lastRecorded < ceiling/2 {
				recorded.belowHalf += dt
			}
			if lastReplayed < ceiling/2 {
				replayed.belowHalf += dt
			}
			if target < lastRecorded {
				recorded.cuts++
			}
			if target > lastRecorded {
				recorded.restores++
			}
		}
		lastStep = step
		lastRecorded = target
		lastReplayed = out
	}
	t.Logf("%s: recorded %.1f s, %.1f s below half the ceiling, %d cuts, %d restores",
		path, recorded.seconds, recorded.belowHalf, recorded.cuts, recorded.restores)
	t.Logf("%s: replayed %.1f s below half the ceiling, %d cuts, %d restores, agree %d/%d",
		path, replayed.belowHalf, replayed.cuts, replayed.restores, replayed.agree, replayed.evaluations)
	return recorded, replayed
}

func TestReplayMiniCleanMotionHolds(t *testing.T) {
	_, replayed := replay(t, "testdata/mini-wifi-clean-motion.csv")
	if replayed.cuts != 0 || replayed.belowHalf != 0 {
		t.Fatalf("clean link: %d cuts, %.1f s below half the ceiling", replayed.cuts, replayed.belowHalf)
	}
	if replayed.agree != replayed.evaluations {
		t.Fatalf("replay disagrees with the Mini's controller at %d of %d evaluations",
			replayed.evaluations-replayed.agree, replayed.evaluations)
	}
}

func TestReplayMiniPolicerCuts(t *testing.T) {
	_, replayed := replay(t, "testdata/mini-wifi-policer-1500k-motion.csv")
	if replayed.cuts < 10 || replayed.belowHalf <= 0.5*replayed.seconds {
		t.Fatalf("1.5 Mbit/s policer: %d cuts, %.1f of %.1f s below half the ceiling",
			replayed.cuts, replayed.belowHalf, replayed.seconds)
	}
}

func TestReplayJetKVMLimitThatComesAndGoes(t *testing.T) {
	_, replayed := replay(t, "testdata/jetkvm-onoff-1500k-heavy-motion.csv")
	if replayed.cuts < 2 || replayed.restores < 2 {
		t.Fatalf("1.5 Mbit/s limit twice: %d cuts, %d restores", replayed.cuts, replayed.restores)
	}
	if replayed.agree != replayed.evaluations {
		t.Fatalf("replay disagrees with the JetKVM's controller at %d of %d evaluations",
			replayed.evaluations-replayed.agree, replayed.evaluations)
	}
}
