package cli

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

func (r *cliRuntime) daemonHostEnv(ctx context.Context, hostEntry, proxy string) ([]string, error) {
	env := append(proxyEnv(proxy), "PIH_CONFIG="+r.configPath)
	manager := r.providerManager()
	policies, err := manager.Policies(ctx)
	if err != nil {
		return nil, err
	}
	if len(policies) == 0 && r.proxyURL == "" {
		return env, nil
	}
	if err := r.checkProxyRequirements(ctx, manager, policies); err != nil {
		return nil, err
	}
	preload, err := hostEgressPath(hostEntry)
	if err != nil {
		return nil, err
	}
	data, err := json.Marshal(policies)
	if err != nil {
		return nil, err
	}
	return append(env, "PIH_CONNECT_PROXY="+proxy, "PIH_PROVIDER_POLICIES="+string(data),
		"NODE_OPTIONS="+hostEgressOptions(os.Getenv("NODE_OPTIONS"), hostEntry, preload)), nil
}

func hostEgressPath(hostEntry string) (string, error) {
	path := filepath.Join(filepath.Dir(hostEntry), "..", "..", "pih-control", "src", "egress-preload.ts")
	info, err := os.Stat(path)
	if err == nil && info.Mode().IsRegular() {
		return path, nil
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	return egressScript("egress-preload.ts")
}

func hostEgressOptions(options, hostEntry, preload string) string {
	// The network environment also reaches Teams subprocesses. Only the Pi
	// host entry can load the preloader, which requires its selected SDK path.
	code := fmt.Sprintf(`import {pathToFileURL} from "node:url";
if (process.argv[1] === %q) await import(pathToFileURL(%q));`, hostEntry, preload)
	return options + " --import=data:text/javascript;base64," + base64.StdEncoding.EncodeToString([]byte(code))
}
