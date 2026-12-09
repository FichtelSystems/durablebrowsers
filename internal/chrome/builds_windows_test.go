package chrome

import (
	"context"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

// Every file of a build is readable and runnable by the app containers Chrome's sandbox uses, inherited
// from the build's folder; the folder around it keeps its own list.
func TestABuildIsOpenToChromesSandbox(t *testing.T) {
	p := Platform()
	s := newBuildServer(t, p, buildFiles(p))
	data := t.TempDir()
	b, _, err := InstallBuild(context.Background(), s.index(), BuildsDir(data), "131")
	if err != nil {
		t.Fatal(err)
	}
	sddl := func(path string) string {
		t.Helper()
		sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
		if err != nil {
			t.Fatal(err)
		}
		return sd.String()
	}
	// AC is S-1-15-2-1 in SDDL; 0x1200a9 is read and execute.
	for _, path := range []string{b.Dir, b.Path} {
		got := sddl(path)
		for _, want := range []string{";0x1200a9;;;AC)", ";0x1200a9;;;S-1-15-2-2)"} {
			if !strings.Contains(got, want) {
				t.Errorf("%s: %s has no %s", path, got, want)
			}
		}
	}
	if got := sddl(BuildsDir(data)); strings.Contains(got, ";;;AC)") || strings.Contains(got, "S-1-15-2-2") {
		t.Errorf("the folder of builds was opened too: %s", got)
	}
}
