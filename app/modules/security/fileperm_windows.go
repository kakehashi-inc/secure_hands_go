//go:build windows

package security

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"unsafe"

	"golang.org/x/sys/windows"
)

// SetUmask does nothing on Windows: access is limited by the ACL that
// MkdirPrivate sets on the data directory and that its files inherit.
func SetUmask() {}

// MkdirPrivate creates the directory path, and any missing parents, with a
// protected ACL that grants full control only to the current user and SYSTEM;
// files created inside inherit it. An existing directory is left unchanged;
// its ACL is verified by CheckPrivateDir.
func MkdirPrivate(path string) error {
	if fi, err := os.Stat(path); err == nil {
		if !fi.IsDir() {
			return &fs.PathError{Op: "mkdir", Path: path, Err: windows.ERROR_DIRECTORY}
		}
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	sd, err := privateSecurityDescriptor()
	if err != nil {
		return err
	}
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	sa := &windows.SecurityAttributes{
		Length:             uint32(unsafe.Sizeof(windows.SecurityAttributes{})),
		SecurityDescriptor: sd,
	}
	if err := windows.CreateDirectory(p, sa); err != nil && !errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		return &fs.PathError{Op: "mkdir", Path: path, Err: err}
	}
	return nil
}

// privateSecurityDescriptor returns a security descriptor owned by the
// current user whose protected DACL grants full control, inherited by files
// and subdirectories, to the current user and SYSTEM only.
func privateSecurityDescriptor() (*windows.SECURITY_DESCRIPTOR, error) {
	user, err := currentUserSID()
	if err != nil {
		return nil, err
	}
	sddl := fmt.Sprintf("O:%sD:P(A;OICI;FA;;;%s)(A;OICI;FA;;;SY)", user, user)
	return windows.SecurityDescriptorFromString(sddl)
}

// currentUserSID returns the SID of the user the process runs as.
func currentUserSID() (*windows.SID, error) {
	tu, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return nil, err
	}
	return tu.User.Sid.Copy()
}

// CheckPrivateDir verifies that only the current user, SYSTEM and the
// Administrators group have access to the directory path and that it is owned
// by the current user or the Administrators group.
func CheckPrivateDir(path string) error {
	fi, err := os.Stat(path)
	if err != nil {
		return err
	}
	if !fi.IsDir() {
		return &fs.PathError{Op: "check", Path: path, Err: windows.ERROR_DIRECTORY}
	}
	return checkACL(path)
}

// CheckPrivateFile verifies that path is a regular file (not a symbolic link)
// that passes the same ACL check as CheckPrivateDir.
func CheckPrivateFile(path string) error {
	fi, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if fi.Mode()&fs.ModeSymlink != 0 {
		return &InsecurePermissionsError{Path: path, Detail: "symbolic link", Fix: "replace it with a regular file"}
	}
	if !fi.Mode().IsRegular() {
		return &InsecurePermissionsError{Path: path, Detail: "not a regular file", Fix: "replace it with a regular file"}
	}
	return checkACL(path)
}

// ACE types that deny access (winnt.h). Only access-allowed entries can grant
// rights, so these never make a path insecure.
const (
	accessDeniedObjectACEType         = 6
	accessDeniedCallbackACEType       = 10
	accessDeniedCallbackObjectACEType = 12
)

// trustedSIDs are the SIDs that may have access to a private file or
// directory: the current user, SYSTEM and the Administrators group.
type trustedSIDs struct {
	user, system, admins *windows.SID
}

// newTrustedSIDs returns the trusted SIDs of the process.
func newTrustedSIDs() (trustedSIDs, error) {
	user, err := currentUserSID()
	if err != nil {
		return trustedSIDs{}, err
	}
	system, err := windows.CreateWellKnownSid(windows.WinLocalSystemSid)
	if err != nil {
		return trustedSIDs{}, err
	}
	admins, err := windows.CreateWellKnownSid(windows.WinBuiltinAdministratorsSid)
	if err != nil {
		return trustedSIDs{}, err
	}
	return trustedSIDs{user: user, system: system, admins: admins}, nil
}

// grantsOthers reports whether dacl lets a SID other than the trusted ones
// have access: dacl is nil (no DACL grants everyone access), an
// access-allowed entry grants rights to another SID, or an entry is of a type
// this check does not interpret.
func (t trustedSIDs) grantsOthers(dacl *windows.ACL) (bool, error) {
	if dacl == nil {
		return true, nil
	}
	for i := uint32(0); i < uint32(dacl.AceCount); i++ {
		var ace *windows.ACCESS_ALLOWED_ACE
		if err := windows.GetAce(dacl, i, &ace); err != nil {
			return false, err
		}
		switch ace.Header.AceType {
		case windows.ACCESS_DENIED_ACE_TYPE, accessDeniedObjectACEType,
			accessDeniedCallbackACEType, accessDeniedCallbackObjectACEType:
			continue
		case windows.ACCESS_ALLOWED_ACE_TYPE:
			if ace.Mask == 0 {
				continue
			}
			sid := (*windows.SID)(unsafe.Pointer(&ace.SidStart))
			if !(sid.Equals(t.user) || sid.Equals(t.system) || sid.Equals(t.admins)) {
				return true, nil
			}
		default:
			// Object, callback and other entry types may grant access in ways
			// this check does not interpret, so they are treated as unsafe.
			return true, nil
		}
	}
	return false, nil
}

// GrantsOthersAccess reports whether the DACL of the file at path lets a
// user other than the current user, SYSTEM and Administrators have access
// (see grantsOthers). The owner is not checked.
func GrantsOthersAccess(path string) (bool, error) {
	t, err := newTrustedSIDs()
	if err != nil {
		return false, err
	}
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return false, &fs.PathError{Op: "check", Path: path, Err: err}
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		return true, nil
	}
	open, err := t.grantsOthers(dacl)
	if err != nil {
		return false, &fs.PathError{Op: "check", Path: path, Err: err}
	}
	return open, nil
}

// checkACL reports an InsecurePermissionsError when the DACL of path is
// missing or NULL, when an access-allowed entry grants rights to a SID other
// than the current user, SYSTEM or Administrators, or when the owner is
// neither the current user nor Administrators.
func checkACL(path string) error {
	t, err := newTrustedSIDs()
	if err != nil {
		return err
	}
	insecure := &InsecurePermissionsError{
		Path: path,
		Fix: fmt.Sprintf(`run icacls "%s" /inheritance:r /grant:r "*%s:(OI)(CI)F" "*S-1-5-18:(OI)(CI)F"`,
			path, t.user),
	}

	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT,
		windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return &fs.PathError{Op: "check", Path: path, Err: err}
	}
	owner, _, err := sd.Owner()
	if err != nil || owner == nil || !(owner.Equals(t.user) || owner.Equals(t.admins)) {
		return insecure
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		return insecure
	}
	open, err := t.grantsOthers(dacl)
	if err != nil {
		return &fs.PathError{Op: "check", Path: path, Err: err}
	}
	if open {
		return insecure
	}
	return nil
}

// RunningAsRoot reports false on Windows, which has no root user.
func RunningAsRoot() bool {
	return false
}
