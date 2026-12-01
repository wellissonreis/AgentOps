//go:build !js

package claude

import (
	"os"
	"syscall"
)

// openFlags refuses symlinks and never blocks on a FIFO.
const openFlags = os.O_RDONLY | syscall.O_NOFOLLOW | syscall.O_NONBLOCK
