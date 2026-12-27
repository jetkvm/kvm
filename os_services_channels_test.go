package kvm

import "testing"

// A sender that offers credit as it writes, and a browser that sends all the
// credit it gets: the bytes on their way stay in the drop's window, and every
// file ends.
func TestGuestDropWindow(t *testing.T) {
	const offer, step = 512 * 1024, 128 * 1024
	sizes := map[uint32]uint64{1: 3 << 20, 2: 700, 3: 0, 4: 1 << 20, 5: 100_000}
	sent := map[uint32]uint64{}
	credit := map[uint32]uint64{}
	drop := &guestDrop{}
	send := func(id uint32, bytes uint64) { credit[id] += bytes }
	for id := range uint32(5) {
		drop.offer(id+1, offer)
		drop.grant(send)
	}
	for round := 0; len(drop.transfers) > 0; round++ {
		if round > 1000 {
			t.Fatalf("the drop stands still: sent %v of %v", sent, sizes)
		}
		onTheWay := uint64(0)
		pieces := map[uint32]uint64{}
		for id, size := range sizes {
			pieces[id] = min(credit[id], size-sent[id])
			onTheWay += pieces[id]
		}
		if onTheWay > guestFileWindow {
			t.Fatalf("%d bytes are on their way, more than the window of %d", onTheWay, guestFileWindow)
		}
		for id, piece := range pieces {
			credit[id] -= piece
			before := sent[id] / step
			sent[id] += piece
			drop.receive(id, int(piece))
			drop.offer(id, (sent[id]/step-before)*step)
			if sent[id] == sizes[id] {
				drop.remove(id)
				delete(sizes, id)
			}
			drop.grant(send)
		}
	}
	if len(sizes) > 0 {
		t.Errorf("files %v ended early, sent %v", sizes, sent)
	}
}
