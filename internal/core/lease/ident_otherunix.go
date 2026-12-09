//go:build unix && !linux

package lease

func startTime(int) string { return "" }
