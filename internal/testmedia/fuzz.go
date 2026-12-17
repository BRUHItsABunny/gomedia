package testmedia

import (
	"math/rand"
	"runtime"
	"testing"
)

// Damage calls try with many damaged versions of data, the same ones every time. try gets a
// file that may be cut off and has some wrong bytes, most of them near the start, where the
// index is. It reports panics, and allocations that are out of proportion.
func Damage(t *testing.T, data []byte, rounds int, try func(data []byte)) {
	t.Helper()
	seen := map[string]bool{}
	for seed := 0; seed < rounds; seed++ {
		random := rand.New(rand.NewSource(int64(seed)))
		damaged := append([]byte(nil), data...)
		if random.Intn(3) == 0 {
			damaged = damaged[:random.Intn(len(damaged))+1]
		}
		for i := random.Intn(6) + 1; i > 0; i-- {
			near := len(damaged)
			if random.Intn(2) == 0 && near > 4000 {
				near = 4000
			}
			at := random.Intn(near)
			damaged[at] = [...]byte{0, 0xff, byte(random.Intn(256)), 0x7f, 0x80, damaged[at] + 1}[random.Intn(6)]
		}
		func() {
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			defer func() {
				if cause := recover(); cause != nil {
					pc := make([]uintptr, 20)
					frames := runtime.CallersFrames(pc[:runtime.Callers(3, pc)])
					place := "?"
					for frame, more := frames.Next(); more; frame, more = frames.Next() {
						if len(frame.Function) > 7 && frame.Function[:7] != "runtime" {
							place = frame.Function
							break
						}
					}
					if !seen[place] {
						seen[place] = true
						t.Errorf("seed %d: panic in %s: %v", seed, place, cause)
					}
				}
			}()
			try(damaged)
			runtime.ReadMemStats(&after)
			if used := after.TotalAlloc - before.TotalAlloc; used > uint64(len(data))*50+64<<20 && !seen["memory"] {
				seen["memory"] = true
				t.Errorf("seed %d: allocated %d MB for a file of %d kB", seed, used>>20, len(data)>>10)
			}
		}()
	}
}
