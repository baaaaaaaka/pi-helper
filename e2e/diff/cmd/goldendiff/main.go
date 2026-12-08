package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"

	"github.com/baaaaaaaka/pi-helper/e2e/diff"
)

func main() {
	manifest := flag.String("manifest", "e2e/baseline/MANIFEST", "path to the frozen manifest")
	cxp := flag.String("cxp", "/home/baka/project/codex-helper", "local cxp repository with origin/main")
	baseline := flag.String("baseline", "", "cxp golden path listed in the manifest")
	flag.Parse()
	if *baseline == "" || flag.NArg() != 1 {
		fmt.Fprintln(os.Stderr, "usage: goldendiff -baseline <manifest path> [options] <pih golden or ->")
		os.Exit(2)
	}
	report, err := compare(*manifest, *cxp, *baseline, flag.Arg(0))
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	if report != "" {
		fmt.Print(report)
		os.Exit(1)
	}
}

func compare(manifestPath, repo, baselinePath, actualPath string) (string, error) {
	f, err := os.Open(manifestPath)
	if err != nil {
		return "", err
	}
	manifest, readErr := diff.ReadManifest(f)
	if err := f.Close(); err != nil {
		return "", err
	}
	if readErr != nil {
		return "", readErr
	}
	if _, ok := manifest[baselinePath]; !ok {
		return "", fmt.Errorf("%s is absent from the manifest", baselinePath)
	}
	var reference bounded
	cmd := exec.Command("git", "-C", repo, "show", "origin/main:"+baselinePath)
	cmd.Stdout, cmd.Stderr = &reference, os.Stderr
	if err := cmd.Run(); err != nil {
		return "", err
	}
	actual, err := readActual(actualPath)
	if err != nil {
		return "", err
	}
	return manifest.Compare(baselinePath, actualPath, reference.data, actual)
}

type bounded struct{ data []byte }

func (w *bounded) Write(p []byte) (int, error) {
	if len(p) > diff.MaxGoldenBytes-len(w.data) {
		return 0, fmt.Errorf("golden exceeds %d bytes", diff.MaxGoldenBytes)
	}
	w.data = append(w.data, p...)
	return len(p), nil
}

func readActual(path string) ([]byte, error) {
	if path == "-" {
		return io.ReadAll(io.LimitReader(os.Stdin, diff.MaxGoldenBytes+1))
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	data, readErr := io.ReadAll(io.LimitReader(f, diff.MaxGoldenBytes+1))
	if err := f.Close(); err != nil {
		return nil, err
	}
	return data, readErr
}
