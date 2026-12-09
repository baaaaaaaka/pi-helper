//go:build !linux && !darwin && !windows

package provider

import "errors"

func exchangeModels(string, string) error { return errors.ErrUnsupported }

func displacedFile(source string) string { return source }
