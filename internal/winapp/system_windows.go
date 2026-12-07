//go:build windows

package winapp

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

type UserRegistry struct{}

func (UserRegistry) String(key, name string) (string, bool, error) {
	k, err := registry.OpenKey(registry.CURRENT_USER, key, registry.QUERY_VALUE)
	if errors.Is(err, registry.ErrNotExist) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	defer k.Close()
	data, _, err := k.GetStringValue(name)
	if errors.Is(err, registry.ErrNotExist) {
		return "", false, nil
	}
	return data, err == nil, err
}

func (UserRegistry) SetString(key, name, value string, expand bool) error {
	k, _, err := registry.CreateKey(registry.CURRENT_USER, key, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	if expand {
		return k.SetExpandStringValue(name, value)
	}
	return k.SetStringValue(name, value)
}

func (UserRegistry) DeleteValue(key, name string) error {
	k, err := registry.OpenKey(registry.CURRENT_USER, key, registry.SET_VALUE)
	if errors.Is(err, registry.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer k.Close()
	if err := k.DeleteValue(name); err != nil && !errors.Is(err, registry.ErrNotExist) {
		return err
	}
	return nil
}

func (UserRegistry) DeleteKey(key string) error {
	err := registry.DeleteKey(registry.CURRENT_USER, key)
	if errors.Is(err, registry.ErrNotExist) {
		return nil
	}
	return err
}

// ShellShortcuts makes .lnk files through the Windows Script Host in a hidden PowerShell.
type ShellShortcuts struct{}

const shortcutScript = `$s=(New-Object -ComObject WScript.Shell).CreateShortcut($env:DB_LNK);` +
	`$s.TargetPath=$env:DB_TARGET;$s.Arguments=$env:DB_ARGS;$s.Description=$env:DB_DESC;` +
	`$s.WorkingDirectory=Split-Path $env:DB_TARGET;$s.IconLocation=$env:DB_TARGET;$s.Save()`

func (ShellShortcuts) Create(file, target, args, description string) error {
	cmd := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-Command", shortcutScript)
	cmd.Env = append(os.Environ(), "DB_LNK="+file, "DB_TARGET="+target, "DB_ARGS="+args, "DB_DESC="+description)
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: 0x08000000} // CREATE_NO_WINDOW
	if out, err := cmd.CombinedOutput(); err != nil {
		return errors.New("powershell: " + err.Error() + ": " + string(out))
	}
	return nil
}

func NotifyEnvironment() {
	env, err := syscall.UTF16PtrFromString("Environment")
	if err != nil {
		return
	}
	user32 := windows.NewLazySystemDLL("user32.dll")
	send := user32.NewProc("SendMessageTimeoutW")
	const (
		hwndBroadcast   = 0xffff
		wmSettingChange = 0x001A
		smtoAbortIfHung = 0x0002
	)
	var result uintptr
	send.Call(hwndBroadcast, wmSettingChange, 0, uintptr(unsafe.Pointer(env)), smtoAbortIfHung, 5000, uintptr(unsafe.Pointer(&result)))
}

func Defaults() (dir, startMenu string, err error) {
	local, err := os.UserCacheDir() // %LocalAppData%
	if err != nil {
		return "", "", err
	}
	roaming, err := os.UserConfigDir() // %AppData%
	if err != nil {
		return "", "", err
	}
	return filepath.Join(local, "Programs", "durablebrowsers"),
		filepath.Join(roaming, "Microsoft", "Windows", "Start Menu", "Programs"), nil
}

func System() (*Installer, error) {
	dir, menu, err := Defaults()
	if err != nil {
		return nil, err
	}
	return &Installer{Dir: dir, StartMenuDir: menu, Reg: UserRegistry{}, Links: ShellShortcuts{}, Notify: NotifyEnvironment}, nil
}

func RestrictFile(path string) error {
	u, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return err
	}
	cmd := exec.Command("icacls.exe", path, "/inheritance:r", "/grant:r", "*"+u.User.Sid.String()+":F")
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: 0x08000000}
	if out, err := cmd.CombinedOutput(); err != nil {
		return errors.New("icacls: " + err.Error() + ": " + string(out))
	}
	return nil
}

// A mode bit means nothing on Windows.
func RestrictDir(dir string) error {
	tok := windows.GetCurrentProcessToken()
	u, err := tok.GetTokenUser()
	if err != nil {
		return err
	}
	sid := u.User.Sid.String()
	cmd := exec.Command("icacls.exe", dir, "/inheritance:r", "/grant:r", "*"+sid+":(OI)(CI)F")
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: 0x08000000}
	if out, err := cmd.CombinedOutput(); err != nil {
		return errors.New("icacls: " + err.Error() + ": " + string(out))
	}
	return nil
}
