package stack

import (
	"os"

	"github.com/baaaaaaaka/pi-helper/internal/proxy/config"
	"github.com/baaaaaaaka/pi-helper/internal/proxy/ssh"
)

func newTunnel(profile config.Profile, socksPort int) (*ssh.Tunnel, error) {
	return ssh.NewTunnel(ssh.TunnelConfig{
		Host:         profile.Host,
		Port:         profile.Port,
		User:         profile.User,
		SocksPort:    socksPort,
		ExtraArgs:    profile.SSHArgs,
		ConfigTarget: ssh.ArgsUseConfigFile(profile.SSHArgs),
		BatchMode:    true,
		Stdout:       os.Stderr,
		Stderr:       os.Stderr,
	})
}

func (opts Options) makeTunnel(profile config.Profile, port int) (tunnelProcess, error) {
	if opts.newTunnel != nil {
		return opts.newTunnel(profile, port)
	}
	tunnel, err := newTunnel(profile, port)
	if err != nil {
		return nil, err
	}
	return tunnel, nil
}
