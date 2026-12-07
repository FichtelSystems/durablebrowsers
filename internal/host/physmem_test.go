package host

import "testing"

func TestPhysicalMemoryIsRead(t *testing.T) {
	if n := PhysicalMemory(); n < 256<<20 {
		t.Fatalf("physical memory %d", n)
	}
}
