//go:build windows

package sandbox

import (
	"errors"
	"fmt"
	"runtime"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	windowsDisableMaxPrivilege = 0x01
	windowsLUAToken            = 0x04
	windowsWriteRestricted     = 0x08
	windowsGroupLogonID        = 0xC0000000
)

var procCreateRestrictedToken = windows.NewLazySystemDLL("advapi32.dll").NewProc("CreateRestrictedToken")

// procSetEntriesInAclW merges new ACEs into an existing ACL. Not wrapped by
// x/sys/windows (its internal setEntriesInAcl is unexported), so it is
// declared directly the same way procCreateRestrictedToken is.
var procSetEntriesInAclW = windows.NewLazySystemDLL("advapi32.dll").NewProc("SetEntriesInAclW")

type windowsLocalSID struct {
	sid *windows.SID
}

func newWindowsLocalSID(value string) (windowsLocalSID, error) {
	ptr, err := windows.UTF16PtrFromString(value)
	if err != nil {
		return windowsLocalSID{}, err
	}
	var sid *windows.SID
	if err := windows.ConvertStringSidToSid(ptr, &sid); err != nil {
		return windowsLocalSID{}, err
	}
	return windowsLocalSID{sid: sid}, nil
}

func (sid windowsLocalSID) close() {
	if sid.sid != nil {
		_, _ = windows.LocalFree(windows.Handle(unsafe.Pointer(sid.sid)))
	}
}

func createWindowsRestrictedTokenForCapabilitySIDs(capabilitySIDStrings []string, writeRestricted bool) (windows.Token, error) {
	if len(capabilitySIDStrings) == 0 {
		return 0, errors.New("windows restricted token requires at least one capability SID")
	}
	capabilitySIDs := make([]windowsLocalSID, 0, len(capabilitySIDStrings))
	for _, value := range capabilitySIDStrings {
		sid, err := newWindowsLocalSID(value)
		if err != nil {
			for _, existing := range capabilitySIDs {
				existing.close()
			}
			return 0, fmt.Errorf("parse windows capability SID %q: %w", value, err)
		}
		capabilitySIDs = append(capabilitySIDs, sid)
	}
	defer func() {
		for _, sid := range capabilitySIDs {
			sid.close()
		}
	}()

	var base windows.Token
	desired := uint32(windows.TOKEN_DUPLICATE |
		windows.TOKEN_QUERY |
		windows.TOKEN_ASSIGN_PRIMARY |
		windows.TOKEN_ADJUST_DEFAULT |
		windows.TOKEN_ADJUST_SESSIONID |
		windows.TOKEN_ADJUST_PRIVILEGES)
	if err := windows.OpenProcessToken(windows.CurrentProcess(), desired, &base); err != nil {
		return 0, fmt.Errorf("open process token: %w", err)
	}
	defer base.Close()
	return createWindowsRestrictedTokenFromBase(base, capabilitySIDs, writeRestricted)
}

func createWindowsRestrictedTokenFromBase(base windows.Token, capabilitySIDs []windowsLocalSID, writeRestricted bool) (windows.Token, error) {
	logonSID, err := copyWindowsLogonSID(base)
	if err != nil {
		return 0, err
	}
	entries := make([]windows.SIDAndAttributes, 0, len(capabilitySIDs)+2)
	for _, sid := range capabilitySIDs {
		entries = append(entries, windows.SIDAndAttributes{Sid: sid.sid})
	}
	entries = append(entries, windows.SIDAndAttributes{Sid: sidFromBytes(logonSID)})

	// See PR #640. Everyone is required: managed PowerShell/.NET fail to
	// initialize without the World SID, and DenyRead stays rejected outright
	// because system DACLs grant BUILTIN\Users, not this list. Residual: writes
	// to arbitrary Everyone-writable paths outside plan coverage stay open (PR #865).
	worldSID, err := windows.CreateWellKnownSid(windows.WinWorldSid)
	if err != nil {
		return 0, fmt.Errorf("create world SID: %w", err)
	}
	entries = append(entries, windows.SIDAndAttributes{Sid: worldSID})

	// See #612.
	flags := uint32(windowsDisableMaxPrivilege | windowsLUAToken)
	if writeRestricted {
		flags |= windowsWriteRestricted
	}
	var restricted windows.Token
	result, _, callErr := procCreateRestrictedToken.Call(
		uintptr(base),
		uintptr(flags),
		0,
		0,
		0,
		0,
		uintptr(len(entries)),
		uintptr(unsafe.Pointer(&entries[0])),
		uintptr(unsafe.Pointer(&restricted)),
	)
	runtime.KeepAlive(logonSID)
	runtime.KeepAlive(entries)
	runtime.KeepAlive(capabilitySIDs)
	if result == 0 {
		if callErr != syscall.Errno(0) {
			return 0, fmt.Errorf("CreateRestrictedToken: %w", callErr)
		}
		return 0, errors.New("CreateRestrictedToken failed")
	}
	if err := enableWindowsTokenPrivilege(restricted, "SeChangeNotifyPrivilege"); err != nil {
		_ = restricted.Close()
		return 0, err
	}
	if err := broadenWindowsRestrictedTokenDefaultDacl(restricted, sidFromBytes(logonSID)); err != nil {
		_ = restricted.Close()
		return 0, err
	}
	runtime.KeepAlive(logonSID)
	return restricted, nil
}

func broadenWindowsRestrictedTokenDefaultDacl(token windows.Token, logonSID *windows.SID) error {
	// CreateRestrictedToken leaves the inherited default DACL untouched, so under
	// WRITE_RESTRICTED the token cannot open self-created pipes/handles; the logon
	// SID (already in the restricted list) is the minimal grant that fixes that
	// without touching file-system access (see windows_acl.go).
	oldDacl, oldDaclBuf, err := windowsTokenDefaultDacl(token)
	if err != nil {
		return fmt.Errorf("read token default DACL: %w", err)
	}
	access := []windows.EXPLICIT_ACCESS{{
		AccessPermissions: windows.GENERIC_READ | windows.GENERIC_WRITE,
		AccessMode:        windows.GRANT_ACCESS,
		Inheritance:       windows.NO_INHERITANCE,
		Trustee: windows.TRUSTEE{
			MultipleTrusteeOperation: windows.NO_MULTIPLE_TRUSTEE,
			TrusteeForm:              windows.TRUSTEE_IS_SID,
			TrusteeType:              windows.TRUSTEE_IS_USER,
			TrusteeValue:             windows.TrusteeValueFromSID(logonSID),
		},
	}}
	newDacl, err := setEntriesInACL(access, oldDacl)
	// oldDacl points INTO oldDaclBuf and is dereferenced by native code above;
	// without this KeepAlive it is GC-eligible before the call reads it.
	runtime.KeepAlive(oldDaclBuf)
	if err != nil {
		return fmt.Errorf("merge token default DACL: %w", err)
	}
	defer func() { _, _ = windows.LocalFree(windows.Handle(unsafe.Pointer(newDacl))) }()
	if err := windowsSetTokenDefaultDacl(token, newDacl); err != nil {
		return fmt.Errorf("set token default DACL: %w", err)
	}
	return nil
}

type windowsTokenDefaultDaclInfo struct {
	DefaultDacl *windows.ACL
}

// windowsTokenDefaultDacl returns the token's default DACL with its backing
// buffer: the *windows.ACL stays valid only while buf stays reachable, so the
// caller must runtime.KeepAlive(buf) until every dereferencing native call completes.
func windowsTokenDefaultDacl(token windows.Token) (*windows.ACL, []byte, error) {
	var size uint32
	err := windows.GetTokenInformation(token, windows.TokenDefaultDacl, nil, 0, &size)
	if err == nil || err != windows.ERROR_INSUFFICIENT_BUFFER {
		return nil, nil, fmt.Errorf("size TokenDefaultDacl: %w", err)
	}
	buf := make([]byte, size)
	if err := windows.GetTokenInformation(token, windows.TokenDefaultDacl, &buf[0], size, &size); err != nil {
		return nil, nil, fmt.Errorf("get TokenDefaultDacl: %w", err)
	}
	info := (*windowsTokenDefaultDaclInfo)(unsafe.Pointer(&buf[0]))
	return info.DefaultDacl, buf, nil
}

func windowsSetTokenDefaultDacl(token windows.Token, dacl *windows.ACL) error {
	info := windowsTokenDefaultDaclInfo{DefaultDacl: dacl}
	err := windows.SetTokenInformation(token, windows.TokenDefaultDacl, (*byte)(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info)))
	runtime.KeepAlive(info)
	return err
}

// setEntriesInACL merges entries into oldACL via Win32 SetEntriesInAclW,
// returning a newly allocated ACL the caller must free with windows.LocalFree.
func setEntriesInACL(entries []windows.EXPLICIT_ACCESS, oldACL *windows.ACL) (*windows.ACL, error) {
	if len(entries) == 0 {
		return nil, errors.New("setEntriesInACL requires at least one entry")
	}
	var newACL *windows.ACL
	// SetEntriesInAclW reports failure in its return value and never sets the
	// thread's last-error, so the trio's second/third returns are meaningless here.
	ret, _, _ := procSetEntriesInAclW.Call(
		uintptr(len(entries)),
		uintptr(unsafe.Pointer(&entries[0])),
		uintptr(unsafe.Pointer(oldACL)),
		uintptr(unsafe.Pointer(&newACL)),
	)
	runtime.KeepAlive(entries)
	if ret != 0 {
		return nil, fmt.Errorf("SetEntriesInAclW: %w", syscall.Errno(ret))
	}
	return newACL, nil
}

func copyWindowsLogonSID(token windows.Token) ([]byte, error) {
	groups, err := token.GetTokenGroups()
	if err == nil {
		if sid := logonSIDFromGroups(groups); sid != nil {
			copied, copyErr := copyWindowsSID(sid)
			runtime.KeepAlive(groups)
			return copied, copyErr
		}
	}
	linked, linkedErr := token.GetLinkedToken()
	if linkedErr == nil {
		defer linked.Close()
		groups, err = linked.GetTokenGroups()
		if err == nil {
			if sid := logonSIDFromGroups(groups); sid != nil {
				copied, copyErr := copyWindowsSID(sid)
				runtime.KeepAlive(groups)
				return copied, copyErr
			}
		}
	}
	if err != nil {
		return nil, fmt.Errorf("read token groups: %w", err)
	}
	return nil, errors.New("logon SID not present on token")
}

func logonSIDFromGroups(groups *windows.Tokengroups) *windows.SID {
	for _, group := range groups.AllGroups() {
		if group.Attributes&windowsGroupLogonID == windowsGroupLogonID {
			return group.Sid
		}
	}
	return nil
}

func copyWindowsSID(sid *windows.SID) ([]byte, error) {
	length := windows.GetLengthSid(sid)
	if length == 0 {
		return nil, errors.New("invalid SID length")
	}
	out := make([]byte, length)
	if err := windows.CopySid(length, sidFromBytes(out), sid); err != nil {
		return nil, err
	}
	return out, nil
}

func sidFromBytes(value []byte) *windows.SID {
	return (*windows.SID)(unsafe.Pointer(&value[0]))
}

func enableWindowsTokenPrivilege(token windows.Token, name string) error {
	namePtr, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return err
	}
	var luid windows.LUID
	if err := windows.LookupPrivilegeValue(nil, namePtr, &luid); err != nil {
		return fmt.Errorf("lookup token privilege %s: %w", name, err)
	}
	privileges := windows.Tokenprivileges{PrivilegeCount: 1}
	privileges.Privileges[0] = windows.LUIDAndAttributes{
		Luid:       luid,
		Attributes: windows.SE_PRIVILEGE_ENABLED,
	}
	if err := windows.AdjustTokenPrivileges(token, false, &privileges, 0, nil, nil); err != nil {
		return fmt.Errorf("enable token privilege %s: %w", name, err)
	}
	return nil
}
