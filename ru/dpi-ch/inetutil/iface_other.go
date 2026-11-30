//go:build !linux

package inetutil

import "errors"

func fallbackLocalInterfaceAddresses() ([]InterfaceAddress, error) {
	return nil, errors.ErrUnsupported
}
