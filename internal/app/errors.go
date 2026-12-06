package app

import (
	"errors"
)

// Sentinel errors for controlled exits.
var (
	ErrCanceled = errors.New("canceled") // user canceled; exit 0
	ErrFatal    = errors.New("fatal")    // caller already logged; exit 1
	ErrOK       = errors.New("ok")       // caller handled it; exit 0
)
