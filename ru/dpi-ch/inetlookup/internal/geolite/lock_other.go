//go:build !linux

package geolite

import "context"

func lockDirectory(context.Context, string) (func(), error) {
	return func() {}, nil
}
