package power

import "os/exec"

func run(action string) error {
	_ = exec.Command("/bin/sync").Run()
	if action == Suspend {
		return exec.Command("/usr/bin/pmset", "sleepnow").Run()
	}
	return exec.Command("/sbin/shutdown", "-h", "now").Run()
}
