//go:build !linux

package fw

import "errors"

// ttyIdleSec is only used on Linux; macOS asks the system instead.
func ttyIdleSec(string) (int, error) { return 0, errors.New("tty idle time needs Linux") }
