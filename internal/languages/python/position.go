package python

// positionFromBytes converts a byte offset into 1-based line/column using a
// precomputed line-start table.
func positionFromBytes(starts []int, off uint32) (int, int) {
	lo, hi := 0, len(starts)-1
	for lo < hi {
		mid := (lo + hi + 1) / 2
		if starts[mid] <= int(off) {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	return lo + 1, int(off) - starts[lo] + 1
}

func lineStarts(src []byte) []int {
	starts := []int{0}
	for i, b := range src {
		if b == '\n' {
			starts = append(starts, i+1)
		}
	}
	return starts
}
