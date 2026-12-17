//go:build !darwin

package snapshot

import "errors"

func clone(_, _ string) error {
	return errors.ErrUnsupported
}
