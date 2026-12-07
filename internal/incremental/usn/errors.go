package usn

import "fmt"

// ErrUnsupportedPlatform is returned on non-Windows platforms.
var ErrUnsupportedPlatform = fmt.Errorf("--usn requires Windows NTFS (current OS is not Windows)")
