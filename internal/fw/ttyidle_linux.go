package fw

import (
	"syscall"
	"time"
)

// ttyIdleSec returns the seconds since a program last read input from tty.
func ttyIdleSec(tty string) (int, error) {
	var st syscall.Stat_t
	if err := syscall.Stat(tty, &st); err != nil {
		return 0, err
	}
	return int(time.Since(time.Unix(st.Atim.Unix())).Seconds()), nil
}
