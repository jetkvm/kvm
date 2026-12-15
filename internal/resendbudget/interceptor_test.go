package resendbudget

import "testing"

func TestNewPacketsAlwaysPass(t *testing.T) {
	var b Budget
	for i := range 70000 {
		if !b.Allow(true, uint16(i), 1200) {
			t.Fatalf("new packet %d was dropped", i)
		}
	}
}

func TestOccasionalLossIsResent(t *testing.T) {
	var b Budget
	var sequence uint16
	for range 1000 {
		for range 19 {
			b.Allow(true, sequence, 1200)
			sequence++
		}
		if !b.Allow(true, sequence-10, 1200) {
			t.Fatalf("resend of %d dropped at 5%% loss", sequence-10)
		}
	}
}

func TestResendStormStaysWithinAQuarterOfTheMedia(t *testing.T) {
	var b Budget
	var sequence uint16
	media, resent := 0, 0
	for range 1000 {
		b.Allow(true, sequence, 1200)
		media += 1200
		sequence++
		for back := uint16(1); back <= 20; back++ {
			if b.Allow(true, sequence-back, 1200) {
				resent += 1200
			}
		}
	}
	if resent > media/shareDivisor {
		t.Fatalf("resent %d bytes for %d bytes of media", resent, media)
	}
	if resent < media/shareDivisor-1200 {
		t.Fatalf("resent only %d bytes for %d bytes of media", resent, media)
	}
}

func TestRetransmissionStreamDoesNotHideNewPackets(t *testing.T) {
	var b Budget
	media := uint16(100)
	rtx := uint16(20000)
	for range 5000 {
		if !b.Allow(true, media, 1200) {
			t.Fatalf("new packet %d was dropped after retransmissions with sequence %d", media, rtx)
		}
		media++
		b.Allow(false, rtx, 1200)
		rtx++
	}
}
