package power

import "os/exec"

func run(action string) error {
	_ = exec.Command("sync").Run()
	if action == Suspend {
		return exec.Command("systemctl", "suspend").Run()
	}
	return exec.Command("systemctl", "poweroff").Run()
}
