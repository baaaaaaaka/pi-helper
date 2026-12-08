//go:build !linux && !darwin

package attach

import (
	"context"
	"errors"
)

func RunTTY(context.Context, func(context.Context, Size) (Link, error)) (Reason, error) {
	return "", errors.New("native terminal attachment is unavailable on this platform")
}
