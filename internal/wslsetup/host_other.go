//go:build !windows

package wslsetup

import "errors"

// NewHost fails: the setup is for Windows.
func NewHost() (Host, error) { return nil, errors.New("this setup only works on Windows") }
