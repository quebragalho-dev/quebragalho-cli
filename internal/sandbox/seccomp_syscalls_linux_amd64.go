//go:build linux && amd64

package sandbox

import "golang.org/x/sys/unix"

var networkDenySyscallsX86_64 = []uint32{
	unix.SYS_CONNECT,
	unix.SYS_ACCEPT,
	unix.SYS_SENDTO,
	unix.SYS_SHUTDOWN,
	unix.SYS_BIND,
	unix.SYS_LISTEN,
	unix.SYS_GETSOCKNAME,
	unix.SYS_GETPEERNAME,
	unix.SYS_SETSOCKOPT,
	unix.SYS_GETSOCKOPT,
	unix.SYS_PTRACE,
	unix.SYS_ACCEPT4,
	unix.SYS_RECVMMSG,
	unix.SYS_SENDMMSG,
	unix.SYS_PROCESS_VM_READV,
	unix.SYS_PROCESS_VM_WRITEV,
	unix.SYS_IO_URING_SETUP,
	unix.SYS_IO_URING_ENTER,
	unix.SYS_IO_URING_REGISTER,
}

var isolatedNetworkGuardSyscallsX86_64 = []uint32{
	unix.SYS_PTRACE,
	unix.SYS_PROCESS_VM_READV,
	unix.SYS_PROCESS_VM_WRITEV,
	unix.SYS_IO_URING_SETUP,
	unix.SYS_IO_URING_ENTER,
	unix.SYS_IO_URING_REGISTER,
}

// Foreign-arch tables stay literal: unix.SYS_* is GOARCH-bound, values pinned by TestSyscallTablesMatchPinnedLinuxABI.
var networkDenySyscallsAARCH64 = []uint32{
	117, 200, 201, 202, 203, 204, 205, 206, 208, 209, 210, 242, 243, 269, 270, 271, 425, 426, 427,
}

var isolatedNetworkGuardSyscallsAARCH64 = []uint32{
	117, 270, 271, 425, 426, 427,
}
