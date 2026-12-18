package power

import (
	"os/exec"
	"unsafe"

	"golang.org/x/sys/windows"
)

var setSuspendState = windows.NewLazySystemDLL("powrprof.dll").NewProc("SetSuspendState")

func run(action string) error {
	if action == Suspend {
		if err := enableShutdownPrivilege(); err != nil {
			return err
		}
		// SetSuspendState(bHibernate=FALSE, bForce=FALSE, bWakeupEventsDisabled=FALSE).
		// "rundll32 powrprof.dll,SetSuspendState" hiberna si la hibernacion esta activa; esto no.
		if r, _, err := setSuspendState.Call(0, 0, 0); r == 0 {
			return err
		}
		return nil
	}
	return exec.Command("shutdown.exe", "/s", "/t", "0").Run()
}

// enableShutdownPrivilege activa SeShutdownPrivilege en el token del proceso
// (la cuenta SYSTEM lo tiene, pero deshabilitado por defecto).
func enableShutdownPrivilege() error {
	var tok windows.Token
	if err := windows.OpenProcessToken(windows.CurrentProcess(),
		windows.TOKEN_ADJUST_PRIVILEGES|windows.TOKEN_QUERY, &tok); err != nil {
		return err
	}
	defer tok.Close()
	var luid windows.LUID
	name, _ := windows.UTF16PtrFromString("SeShutdownPrivilege")
	if err := windows.LookupPrivilegeValue(nil, name, &luid); err != nil {
		return err
	}
	tp := windows.Tokenprivileges{PrivilegeCount: 1}
	tp.Privileges[0] = windows.LUIDAndAttributes{Luid: luid, Attributes: windows.SE_PRIVILEGE_ENABLED}
	return windows.AdjustTokenPrivileges(tok, false, &tp, uint32(unsafe.Sizeof(tp)), nil, nil)
}
