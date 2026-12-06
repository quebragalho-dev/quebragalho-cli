package sandbox

type sockFilter struct {
	Code uint16
	Jt   uint8
	Jf   uint8
	K    uint32
}

const (
	bpfLDWABS = 0x20
	bpfJEQK   = 0x15
	bpfRETK   = 0x06

	auditArchX86_64  = 0xC000003E
	auditArchAARCH64 = 0xC00000B7

	nrSocketX86_64      = 41
	nrSocketAARCH64     = 198
	nrSocketpairX86_64  = 53
	nrSocketpairAARCH64 = 199

	afUnix = 1

	seccompRetAllow = 0x7FFF0000
	seccompRetErrno = 0x00050000
	errnoEPERM      = 1

	seccompOffsetNr   = 0
	seccompOffsetArch = 4
	seccompOffsetArg0 = 16
)

// Fail-open on unknown arch is intentional: block only where the syscall ABI is known.
func unixSocketBlockFilter() []sockFilter {
	return []sockFilter{
		{Code: bpfLDWABS, K: seccompOffsetArch},
		{Code: bpfJEQK, K: auditArchX86_64, Jt: 2, Jf: 0},
		{Code: bpfJEQK, K: auditArchAARCH64, Jt: 3, Jf: 0},
		{Code: bpfRETK, K: seccompRetAllow},
		{Code: bpfLDWABS, K: seccompOffsetNr},
		{Code: bpfJEQK, K: nrSocketX86_64, Jt: 2, Jf: 4},
		{Code: bpfLDWABS, K: seccompOffsetNr},
		{Code: bpfJEQK, K: nrSocketAARCH64, Jt: 0, Jf: 2},
		{Code: bpfLDWABS, K: seccompOffsetArg0},
		{Code: bpfJEQK, K: afUnix, Jt: 1, Jf: 0},
		{Code: bpfRETK, K: seccompRetAllow},
		{Code: bpfRETK, K: seccompRetErrno | errnoEPERM},
	}
}

func networkDenySeccompFilter() []sockFilter {
	x86Section := networkDenySection(nrSocketX86_64, nrSocketpairX86_64, networkDenySyscallsX86_64)
	armSection := networkDenySection(nrSocketAARCH64, nrSocketpairAARCH64, networkDenySyscallsAARCH64)
	program := []sockFilter{
		{Code: bpfLDWABS, K: seccompOffsetArch},
		{Code: bpfJEQK, K: auditArchX86_64, Jt: 0, Jf: uint8(len(x86Section))},
	}
	program = append(program, x86Section...)
	program = append(program, sockFilter{Code: bpfJEQK, K: auditArchAARCH64, Jt: 0, Jf: uint8(len(armSection))})
	program = append(program, armSection...)
	program = append(program, sockFilter{Code: bpfRETK, K: seccompRetAllow})
	return program
}

func isolatedNetworkGuardFilter() []sockFilter {
	x86Section := syscallDenySection(isolatedNetworkGuardSyscallsX86_64)
	armSection := syscallDenySection(isolatedNetworkGuardSyscallsAARCH64)
	program := []sockFilter{
		{Code: bpfLDWABS, K: seccompOffsetArch},
		{Code: bpfJEQK, K: auditArchX86_64, Jt: 0, Jf: uint8(len(x86Section))},
	}
	program = append(program, x86Section...)
	program = append(program, sockFilter{Code: bpfJEQK, K: auditArchAARCH64, Jt: 0, Jf: uint8(len(armSection))})
	program = append(program, armSection...)
	program = append(program, sockFilter{Code: bpfRETK, K: seccompRetAllow})
	return program
}

func syscallDenySection(deniedSyscalls []uint32) []sockFilter {
	section := []sockFilter{{Code: bpfLDWABS, K: seccompOffsetNr}}
	for _, nr := range deniedSyscalls {
		section = append(section,
			sockFilter{Code: bpfJEQK, K: nr, Jt: 0, Jf: 1},
			sockFilter{Code: bpfRETK, K: seccompRetErrno | errnoEPERM},
		)
	}
	return append(section, sockFilter{Code: bpfRETK, K: seccompRetAllow})
}

func networkDenySection(socketNr uint32, socketpairNr uint32, deniedSyscalls []uint32) []sockFilter {
	section := []sockFilter{{Code: bpfLDWABS, K: seccompOffsetNr}}
	for _, nr := range deniedSyscalls {
		section = append(section,
			sockFilter{Code: bpfJEQK, K: nr, Jt: 0, Jf: 1},
			sockFilter{Code: bpfRETK, K: seccompRetErrno | errnoEPERM},
		)
	}
	section = appendNetworkSocketCheck(section, socketNr, true)
	section = appendNetworkSocketCheck(section, socketpairNr, false)
	section = append(section, sockFilter{Code: bpfRETK, K: seccompRetAllow})
	return section
}

func appendNetworkSocketCheck(section []sockFilter, nr uint32, reloadSyscallNumber bool) []sockFilter {
	section = append(section,
		sockFilter{Code: bpfJEQK, K: nr, Jt: 0, Jf: 4},
		sockFilter{Code: bpfLDWABS, K: seccompOffsetArg0},
		sockFilter{Code: bpfJEQK, K: afUnix, Jt: 1, Jf: 0},
		sockFilter{Code: bpfRETK, K: seccompRetErrno | errnoEPERM},
		sockFilter{Code: bpfRETK, K: seccompRetAllow},
	)
	if reloadSyscallNumber {
		section = append(section, sockFilter{Code: bpfLDWABS, K: seccompOffsetNr})
	}
	return section
}
