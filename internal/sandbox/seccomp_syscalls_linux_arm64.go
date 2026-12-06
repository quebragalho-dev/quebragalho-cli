//go:build linux && arm64

package sandbox

import "golang.org/x/sys/unix"

var networkDenySyscallsAARCH64 = []uint32{
	unix.SYS_PTRACE,
	unix.SYS_BIND,
	unix.SYS_LISTEN,
	unix.SYS_ACCEPT,
	unix.SYS_CONNECT,
	unix.SYS_GETSOCKNAME,
	unix.SYS_GETPEERNAME,
	unix.SYS_SENDTO,
	unix.SYS_SETSOCKOPT,
	unix.SYS_GETSOCKOPT,
	unix.SYS_SHUTDOWN,
	unix.SYS_ACCEPT4,
	unix.SYS_RECVMMSG,
	unix.SYS_SENDMMSG,
	unix.SYS_PROCESS_VM_READV,
	unix.SYS_PROCESS_VM_WRITEV,
	unix.SYS_IO_URING_SETUP,
	unix.SYS_IO_URING_ENTER,
	unix.SYS_IO_URING_REGISTER,
}

var isolatedNetworkGuardSyscallsAARCH64 = []uint32{
	unix.SYS_PTRACE,
	unix.SYS_PROCESS_VM_READV,
	unix.SYS_PROCESS_VM_WRITEV,
	unix.SYS_IO_URING_SETUP,
	unix.SYS_IO_URING_ENTER,
	unix.SYS_IO_URING_REGISTER,
}

// Foreign-arch tables stay literal: unix.SYS_* is GOARCH-bound, values pinned by TestSyscallTablesMatchPinnedLinuxABI.
var networkDenySyscallsX86_64 = []uint32{
	42, 43, 44, 48, 49, 50, 51, 52, 54, 55, 101, 288, 299, 307, 310, 311, 425, 426, 427,
}

var isolatedNetworkGuardSyscallsX86_64 = []uint32{
	101, 310, 311, 425, 426, 427,
}
