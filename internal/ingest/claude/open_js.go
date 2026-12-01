package claude

import "os"

// js has neither O_NOFOLLOW nor O_NONBLOCK. Transcripts are still listed only
// when they are regular files, and the browser has no symlinks or FIFOs.
const openFlags = os.O_RDONLY
