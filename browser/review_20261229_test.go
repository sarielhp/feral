package browser

import (
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"testing"
	"time"
)

func TestReviewDec29ReapOpeners(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("uses Linux procfs to distinguish an exited child from one that has been reaped")
	}
	var procs []string
	for range 8 {
		cmd := exec.Command("true")
		if err := launch(cmd); err != nil {
			t.Fatal(err)
		}
		procs = append(procs, fmt.Sprintf("/proc/%d", cmd.Process.Pid))
	}
	deadline := time.Now().Add(3 * time.Second)
	for _, proc := range procs {
		for {
			_, err := os.Stat(proc)
			if os.IsNotExist(err) {
				break
			}
			if err != nil || time.Now().After(deadline) {
				t.Fatalf("%s remains after exit: %v", proc, err)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
}
