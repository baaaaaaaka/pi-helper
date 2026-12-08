// Command pty puts a test child on a real terminal while exposing its input and output as pipes.
package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"syscall"

	"golang.org/x/sys/unix"
)

const maxScreenBytes = 8 << 20

func terminal() (*os.File, *os.File, error) {
	master, err := os.OpenFile("/dev/ptmx", os.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		return nil, nil, err
	}
	slave, err := openSlave(master.Fd())
	if err != nil {
		return nil, nil, errors.Join(err, master.Close())
	}
	return master, slave, nil
}

func openSlave(fd uintptr) (*os.File, error) {
	if err := unix.IoctlSetPointerInt(int(fd), unix.TIOCSPTLCK, 0); err != nil {
		return nil, err
	}
	number, err := unix.IoctlGetInt(int(fd), unix.TIOCGPTN)
	if err != nil {
		return nil, err
	}
	if err := unix.IoctlSetWinsize(int(fd), unix.TIOCSWINSZ, &unix.Winsize{Row: 30, Col: 120}); err != nil {
		return nil, err
	}
	return os.OpenFile("/dev/pts/"+strconv.Itoa(number), os.O_RDWR|unix.O_NOCTTY, 0)
}

func run(args []string, input io.Reader, output io.Writer) error {
	if len(args) == 0 {
		return errors.New("pty requires a command")
	}
	master, slave, err := terminal()
	if err != nil {
		return err
	}
	defer master.Close()
	child := exec.Command(args[0], args[1:]...)
	child.Stdin, child.Stdout, child.Stderr = slave, slave, slave
	child.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true, Pdeathsig: syscall.SIGKILL}
	if err := child.Start(); err != nil {
		return errors.Join(err, slave.Close())
	}
	if err := slave.Close(); err != nil {
		return errors.Join(err, child.Process.Kill(), child.Wait())
	}
	go func() {
		if _, err := io.Copy(master, io.LimitReader(input, maxScreenBytes)); err != nil && !errors.Is(err, os.ErrClosed) {
			fmt.Fprintln(os.Stderr, err)
		}
	}()
	written, readErr := io.Copy(output, io.LimitReader(master, maxScreenBytes))
	if written == maxScreenBytes {
		readErr = errors.Join(readErr, errors.New("terminal output limit exceeded"))
	}
	if errors.Is(readErr, unix.EIO) {
		readErr = nil
	}
	if readErr != nil {
		return errors.Join(readErr, child.Process.Kill(), child.Wait())
	}
	return child.Wait()
}

func main() {
	if err := run(os.Args[1:], os.Stdin, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
