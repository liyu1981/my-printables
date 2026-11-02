//go:build windows

package imports

func freeDiskBytes(string) (uint64, error) { return 0, nil }
