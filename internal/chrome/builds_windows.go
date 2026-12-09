package chrome

import (
	"fmt"

	"golang.org/x/sys/windows"
)

// The app containers Chrome's sandboxed processes run in. They must read and run the browser's files:
// without it Chrome says "Sandbox cannot access executable" and its network service crashes at every start
// and starts again (seen with a build in the data folder, 2026-12-07; the installed Chrome in Program Files
// has these entries from Windows).
var sandboxSIDs = []string{
	"S-1-15-2-1", // ALL APPLICATION PACKAGES
	"S-1-15-2-2", // ALL RESTRICTED APPLICATION PACKAGES
}

// openToSandbox gives the app containers read and run on a folder and, inherited, on what is made in it.
// It is called on a build's folder before anything is unpacked into it. A build is a public program, never
// a secret: the data folder around it stays closed to other users.
func openToSandbox(dir string) error {
	sd, err := windows.GetNamedSecurityInfo(dir, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return fmt.Errorf("chrome: read the access list of %s: %w", dir, err)
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		return fmt.Errorf("chrome: read the access list of %s: %w", dir, err)
	}
	entries := make([]windows.EXPLICIT_ACCESS, 0, len(sandboxSIDs))
	for _, s := range sandboxSIDs {
		sid, err := windows.StringToSid(s)
		if err != nil {
			return err
		}
		entries = append(entries, windows.EXPLICIT_ACCESS{
			AccessPermissions: windows.GENERIC_READ | windows.GENERIC_EXECUTE,
			AccessMode:        windows.GRANT_ACCESS,
			Inheritance:       windows.SUB_CONTAINERS_AND_OBJECTS_INHERIT,
			Trustee: windows.TRUSTEE{
				TrusteeForm:  windows.TRUSTEE_IS_SID,
				TrusteeType:  windows.TRUSTEE_IS_WELL_KNOWN_GROUP,
				TrusteeValue: windows.TrusteeValueFromSID(sid),
			},
		})
	}
	acl, err := windows.ACLFromEntries(entries, dacl)
	if err != nil {
		return fmt.Errorf("chrome: make the access list of %s: %w", dir, err)
	}
	if err := windows.SetNamedSecurityInfo(dir, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION, nil, nil, acl, nil); err != nil {
		return fmt.Errorf("chrome: let Chrome's sandbox read %s: %w", dir, err)
	}
	return nil
}
