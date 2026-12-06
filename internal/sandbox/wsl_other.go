//go:build !linux

package sandbox

func detectWSL() WSLInfo { return WSLInfo{} }
