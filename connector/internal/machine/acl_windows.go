//go:build windows

package machine

// The ACL of the single folder: `%USERPROFILE%\.agora\` and everything in it
// are only accessible to the user. Protected DACL (the profile's inheritance
// is cut), a single entry: the user's SID, full control, inherited by
// subfolders and files. It is what protects the local socket (Windows has no
// peer uid).

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

func currentSID() (*windows.SID, error) {
	u, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return nil, err
	}
	return u.User.Sid.Copy()
}

// CurrentSID: the user's SID ("S-1-5-21-…"), for the scheduled task.
func CurrentSID() (string, error) {
	s, err := currentSID()
	if err != nil {
		return "", err
	}
	return s.String(), nil
}

// ProtectDir sets the "user only" ACL on `chemin` (and propagates it to
// its content).
func ProtectDir(path string) error {
	sid, err := currentSID()
	if err != nil {
		return err
	}
	acl, err := windows.ACLFromEntries([]windows.EXPLICIT_ACCESS{{
		AccessPermissions: windows.GENERIC_ALL,
		AccessMode:        windows.GRANT_ACCESS,
		Inheritance:       windows.SUB_CONTAINERS_AND_OBJECTS_INHERIT,
		Trustee: windows.TRUSTEE{
			TrusteeForm:  windows.TRUSTEE_IS_SID,
			TrusteeType:  windows.TRUSTEE_IS_USER,
			TrusteeValue: windows.TrusteeValueFromSID(sid),
		},
	}}, nil)
	if err != nil {
		return err
	}
	return windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, acl, nil)
}

// ProtectedFolder: "" if the DACL of `chemin` is protected and only allows
// the user; otherwise what is wrong.
func ProtectedFolder(path string) string {
	sid, err := currentSID()
	if err != nil {
		return "unreadable user SID"
	}
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return "unreadable ACL (" + err.Error() + ")"
	}
	ctl, _, err := sd.Control()
	if err != nil {
		return "unreadable ACL"
	}
	if ctl&windows.SE_DACL_PROTECTED == 0 {
		return "ACL inherited from profile (not restricted to user)"
	}
	dacl, _, err := sd.DACL()
	if err != nil || dacl == nil {
		return "missing ACL (open to everyone)"
	}
	for i := uint32(0); i < uint32(dacl.AceCount); i++ {
		var ace *windows.ACCESS_ALLOWED_ACE
		if err := windows.GetAce(dacl, i, &ace); err != nil {
			return "unreadable ACL"
		}
		if ace.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE {
			continue
		}
		other := (*windows.SID)(unsafe.Pointer(&ace.SidStart))
		if !other.Equals(sid) {
			return "ACL open to " + other.String()
		}
	}
	return ""
}
