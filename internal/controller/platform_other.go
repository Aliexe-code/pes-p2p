//go:build !windows

package controller

import "errors"

// PES 2013 and ViGEmBus are Windows-only, so device access is too.
// The mapping/engine still run anywhere (tests, tooling); opening
// a real or virtual pad explains itself instead of failing oddly.

func OpenLocal(index int) (Source, error) {
	return nil, errors.New("reading your controller needs Windows (XInput), where PES 2013 runs. Fix: run pescoop on the Windows PC with PES 2013 and your pad plugged in")
}

func OpenVirtual() (Sink, error) {
	return nil, errors.New("the virtual Xbox 360 pad needs Windows and the ViGEmBus driver. Fix: run pescoop on the Windows PC with PES 2013; if ViGEmBus is missing there, reinstall pescoop (driver bundled in the installer) or install ViGEmBus 1.22.0, then restart pescoop")
}
