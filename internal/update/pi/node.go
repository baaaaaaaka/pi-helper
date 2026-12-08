package pi

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/baaaaaaaka/pi-helper/internal/assets"
	"golang.org/x/mod/semver"
)

const minNode = "v22.19.0"

type NodeResolver struct {
	SystemNode string
	SystemNPM  string
	Version    func(context.Context, string) (string, error)
	Assets     *assets.Manager
	PrivatePin *assets.Asset
}

type Runtime struct {
	Node string
	NPM  string
	ref  *assets.Reference
}

func (r Runtime) Close() error {
	if r.ref != nil {
		return r.ref.Close()
	}
	return nil
}

func (r NodeResolver) Acquire(ctx context.Context) (Runtime, error) {
	system, sysErr := r.system(ctx)
	if sysErr == nil {
		return system, nil
	}
	if err := ctx.Err(); err != nil {
		return Runtime{}, err
	}
	pin := r.PrivatePin
	if pin == nil {
		pin = privateNodePin(runtime.GOOS, runtime.GOARCH)
	}
	if pin == nil || r.Assets == nil {
		err := fmt.Errorf("private Node pin and asset manager required for %s/%s: %w", runtime.GOOS, runtime.GOARCH, sysErr)
		return Runtime{}, &assets.Error{Kind: assets.Unsupported, Op: "resolve Node", Err: err}
	}
	ref, err := r.Assets.Acquire(ctx, *pin)
	if err != nil {
		return Runtime{}, err
	}
	node, npm := distributionPaths(ref.Path, runtime.GOOS)
	if err := r.checkVersion(ctx, node); err != nil {
		return Runtime{}, errors.Join(err, ref.Close())
	}
	if err := regular(npm); err != nil {
		return Runtime{}, errors.Join(err, ref.Close())
	}
	return Runtime{Node: node, NPM: npm, ref: ref}, nil
}

func (r NodeResolver) system(ctx context.Context) (Runtime, error) {
	node := r.SystemNode
	if node == "" {
		var err error
		node, err = exec.LookPath("node")
		if err != nil {
			return Runtime{}, err
		}
	}
	if err := r.checkVersion(ctx, node); err != nil {
		return Runtime{}, err
	}
	npm := r.SystemNPM
	if npm == "" {
		var err error
		npm, err = systemNPM(node)
		if err != nil {
			return Runtime{}, err
		}
	}
	return Runtime{Node: node, NPM: npm}, nil
}

func (r NodeResolver) checkVersion(ctx context.Context, node string) error {
	version := r.Version
	if version == nil {
		version = func(ctx context.Context, node string) (string, error) {
			return runCommand(ctx, nil, node, "--version")
		}
	}
	out, err := version(ctx, node)
	if err != nil {
		return fmt.Errorf("detect Node version: %w", err)
	}
	v := strings.TrimSpace(out)
	if !semver.IsValid(v) || semver.Compare(v, minNode) < 0 {
		return fmt.Errorf("Node version %q is below %s or invalid", v, minNode)
	}
	return nil
}

func systemNPM(node string) (string, error) {
	if runtime.GOOS == "windows" {
		_, npm := distributionPaths(filepath.Dir(node), runtime.GOOS)
		return npm, regular(npm)
	}
	npm, err := exec.LookPath("npm")
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(npm)
}

func distributionPaths(dir, goos string) (node, npm string) {
	if goos == "windows" {
		return filepath.Join(dir, "node.exe"), filepath.Join(dir, "node_modules", "npm", "bin", "npm-cli.js")
	}
	return filepath.Join(dir, "bin", "node"), filepath.Join(dir, "lib", "node_modules", "npm", "bin", "npm-cli.js")
}

func privateNodePin(goos, goarch string) *assets.Asset {
	if goos != "linux" || goarch != "amd64" {
		return nil
	}
	const release = "v22.21.1/node-v22.21.1-linux-x64.tar.xz"
	return &assets.Asset{
		URL:     "https://nodejs.org/dist/" + release,
		Mirrors: []string{"https://cdn.npmmirror.com/binaries/node/" + release},
		SHA256:  "680d3f30b24a7ff24b98db5e96f294c0070f8f9078df658da1bce1b9c9873c88",
		Size:    30_815_588,
		Format:  assets.FormatTarXZ,
	}
}
