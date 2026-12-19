//go:build !windows

package tasks

import "syscall"

var tooManyLinks error = syscall.EMLINK
