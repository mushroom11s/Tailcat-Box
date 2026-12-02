package deskcap

import "testing"

func TestAVCCFromAnnexB(t *testing.T) {
	annex := []byte{
		0, 0, 0, 1, 0x67, 0x42, 0x00, 0x1e, 0xab,
		0, 0, 0, 1, 0x68, 0xce, 0x38, 0x80,
		0, 0, 0, 1, 0x65, 0x88, 0x84,
	}
	nals := annexBSplit(annex)
	if len(nals) != 3 {
		t.Fatalf("nals=%d", len(nals))
	}
	desc, codec, ok := avcCFromNALs(nals)
	if !ok || codec != "avc1.42001E" {
		t.Fatalf("codec=%s ok=%v desc=%x", codec, ok, desc)
	}
	if desc[0] != 1 || desc[1] != 0x42 {
		t.Fatalf("avcC=%x", desc)
	}
	frame := avccFrame(nals, true)
	if len(frame) < 8 || frame[4] != 0x67 {
		t.Fatalf("frame=%x", frame)
	}
	delta := avccFrame(nals, false)
	if len(delta) == 0 || delta[4] != 0x65 {
		t.Fatalf("delta=%x", delta)
	}
	if !nalIsKey(nals) {
		t.Fatal("idr was missed")
	}
}
