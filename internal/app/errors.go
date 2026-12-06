package app

import (
	"errors"
)

// Sentinel errors for controlled exits.
var (
	ErrOK    = errors.New("ok")    // caller handled it; exit 0
	ErrFatal = errors.New("fatal") // caller already logged; exit 1
)

var ErrCanceled = errors.New("canceled")
