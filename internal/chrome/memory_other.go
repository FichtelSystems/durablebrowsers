//go:build !windows

package chrome

import (
	"os"
	"strconv"
	"strings"
)

func Memory(h Holder) (workingSet, private uint64, ok bool) {
	data, err := os.ReadFile("/proc/" + strconv.Itoa(h.PID) + "/status")
	if err != nil {
		return 0, 0, false
	}
	kb := func(name string) uint64 {
		for line := range strings.SplitSeq(string(data), "\n") {
			if rest, found := strings.CutPrefix(line, name+":"); found {
				if f := strings.Fields(rest); len(f) > 0 {
					n, _ := strconv.ParseUint(f[0], 10, 64)
					return n * 1024
				}
			}
		}
		return 0
	}
	return kb("VmRSS"), kb("RssAnon"), true
}
