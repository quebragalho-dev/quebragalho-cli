//go:build !(linux && (amd64 || arm64))

package sandbox

// Fallback mirrors the Linux ABI tables for non-Linux builds, where unix.SYS_*
// holds native (non-Linux) numbers and the BPF unit tests still assert Linux programs.
var networkDenySyscallsX86_64 = []uint32{
	42,
	43,
	44,
	48,
	49,
	50,
	51,
	52,
	54,
	55,
	101,
	288,
	299,
	307,
	310,
	311,
	425,
	426,
	427,
}

var networkDenySyscallsAARCH64 = []uint32{
	117,
	200,
	201,
	202,
	203,
	204,
	205,
	206,
	208,
	209,
	210,
	242,
	243,
	269,
	270,
	271,
	425,
	426,
	427,
}

var isolatedNetworkGuardSyscallsX86_64 = []uint32{
	101,
	310,
	311,
	425,
	426,
	427,
}

var isolatedNetworkGuardSyscallsAARCH64 = []uint32{
	117,
	270,
	271,
	425,
	426,
	427,
}
