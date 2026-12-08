//go:build !linux

package service

import (
	"context"
	"errors"
	"io"
)

var errLocalPlatform = errors.New("pih local supervisor requires Linux")

func (*Manager) startLocal(context.Context, Spec) error     { return errLocalPlatform }
func (*Manager) stopLocal(context.Context) error            { return errLocalPlatform }
func (*Manager) Supervise(context.Context, io.Writer) error { return errLocalPlatform }
func runDaemon(context.Context, Spec, io.Writer) error      { return errLocalPlatform }
