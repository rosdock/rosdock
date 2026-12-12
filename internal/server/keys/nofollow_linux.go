package keys

import "syscall"

// syscallNoFollow refuses to open a symlink in place of the key file.
const syscallNoFollow = syscall.O_NOFOLLOW
