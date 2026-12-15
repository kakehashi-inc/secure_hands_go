//go:build windows

package security

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"
)

func TestMkdirAndCheckPrivateDir(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data")
	if err := MkdirPrivate(dir); err != nil {
		t.Fatal(err)
	}
	if err := CheckPrivateDir(dir); err != nil {
		t.Errorf("CheckPrivateDir on the created directory: %v", err)
	}
	// Files created inside inherit the ACL.
	path := filepath.Join(dir, "secret.key")
	if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := CheckPrivateFile(path); err != nil {
		t.Errorf("CheckPrivateFile on an inherited file: %v", err)
	}
}

func TestCheckPrivateDirRejectsEveryone(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data")
	if err := MkdirPrivate(dir); err != nil {
		t.Fatal(err)
	}
	user, err := currentUserSID()
	if err != nil {
		t.Fatal(err)
	}
	// Grant Everyone (WD) read access in addition to the owner.
	sd, err := windows.SecurityDescriptorFromString("D:P(A;OICI;FA;;;" + user.String() + ")(A;OICI;FR;;;WD)")
	if err != nil {
		t.Fatal(err)
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		t.Fatal(err)
	}
	if err := windows.SetNamedSecurityInfo(dir, windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, dacl, nil); err != nil {
		t.Fatal(err)
	}
	var insecure *InsecurePermissionsError
	if err := CheckPrivateDir(dir); !errors.As(err, &insecure) {
		t.Errorf("CheckPrivateDir with an Everyone entry = %v, want InsecurePermissionsError", err)
	}
}

func TestGrantsOthersAccess(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data")
	if err := MkdirPrivate(dir); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "key.pem")
	if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if open, err := GrantsOthersAccess(path); err != nil || open {
		t.Errorf("GrantsOthersAccess on a private file = %v, %v", open, err)
	}
	user, err := currentUserSID()
	if err != nil {
		t.Fatal(err)
	}
	sd, err := windows.SecurityDescriptorFromString("D:P(A;;FA;;;" + user.String() + ")(A;;FR;;;BU)")
	if err != nil {
		t.Fatal(err)
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		t.Fatal(err)
	}
	if err := windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, dacl, nil); err != nil {
		t.Fatal(err)
	}
	if open, err := GrantsOthersAccess(path); err != nil || !open {
		t.Errorf("GrantsOthersAccess with a Users entry = %v, %v", open, err)
	}
}
