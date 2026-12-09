package asr

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

func TestWindowsImagePath(t *testing.T) {
	const tail = "runtime\\llama-server.exe"
	for _, tc := range []struct{ path, want string }{
		{"llama-server.exe", "llama-server.exe"},
		{"C:/cache/../" + tail, "\\\\?\\C:\\" + tail},
		{"\\\\host\\share\\" + tail, "\\\\?\\UNC\\host\\share\\" + tail},
		{"\\\\?\\C:\\" + tail, "\\\\?\\C:\\" + tail},
		{"\\\\?\\UNC\\host\\share\\" + tail, "\\\\?\\UNC\\host\\share\\" + tail},
		{"\\\\.\\C:\\" + tail, "\\\\.\\C:\\" + tail},
		{"\\??\\C:\\" + tail, "\\??\\C:\\" + tail},
	} {
		t.Run(tc.path, func(t *testing.T) {
			got, err := windowsImagePath(tc.path)
			if err != nil || got != tc.want {
				t.Fatalf("windowsImagePath(%q) = %q, %v, want %q", tc.path, got, err, tc.want)
			}
		})
	}
}

func TestWindowsLaunchLongImagePath(t *testing.T) {
	const child = "ASR_TEST_LONG_IMAGE_PATH"
	if path := os.Getenv(child); path != "" {
		image, err := os.Executable()
		if image != "\\\\?\\"+path || err != nil {
			t.Fatalf("child image = %q, %v, want extended path to %q", image, err, path)
		}
		if os.Args[0] != path {
			t.Fatalf("child argv[0] = %q, want %q", os.Args[0], path)
		}
		return
	}

	part := strings.Repeat("long directory ", 8) + "end"
	dir := filepath.Join(t.TempDir(), part, part, part)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "probe.exe")
	if err := os.WriteFile(path, self(t), 0o700); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(path, "-test.run=^TestWindowsLaunchLongImagePath$")
	cmd.Env = append(childEnv(), child+"="+path)
	if out, stderr, err := run(t.Context(), cmd); err != nil {
		t.Fatalf("launch long image: %v\n%s%s", err, out, stderr)
	}
}

func TestWindowsASRLaunchConfiguresProcessTreeAndPipeBounds(t *testing.T) {
	cmd := exec.Command(fakeCmd(t))
	proc, err := startProc(cmd, terminateWithOwner)
	if err != nil {
		t.Fatal(err)
	}
	defer proc.release()
	if err := cmd.Wait(); err != nil {
		t.Fatal(err)
	}
	if proc.job == 0 || cmd.SysProcAttr.CreationFlags&windows.CREATE_SUSPENDED == 0 || cmd.WaitDelay <= 0 {
		t.Fatal("ASR subprocess lacks job enrollment before execution or a pipe drain limit")
	}
}
