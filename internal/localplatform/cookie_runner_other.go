//go:build !linux

package localplatform

import (
	"context"
	"errors"
)

func runWithCookies(context.Context, []byte, ...string) ([]byte, []byte, error) {
	return nil, nil, errors.New("local Chaturbate cookie extraction requires Linux/Docker")
}
